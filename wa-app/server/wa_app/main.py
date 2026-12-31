"""App factory and the `wa-app` console entry point."""

import asyncio
import contextlib
import logging
import traceback
from pathlib import Path

import uvicorn
from starlette.applications import Starlette
from starlette.exceptions import HTTPException
from starlette.middleware import Middleware
from starlette.middleware.gzip import DEFAULT_EXCLUDED_CONTENT_TYPES, GZipMiddleware
from starlette.requests import Request
from starlette.responses import JSONResponse, Response
from starlette.routing import Mount, Route
from starlette.staticfiles import StaticFiles
from starlette.types import Scope

from . import agent_api, api, appdb, auth, config, history, live, mcp_lib, notify, reminders, search, sending
from .ai.drafts import DraftWorker
from .auth import AuthMiddleware
from .config import Settings
from .headers import SecurityHeadersMiddleware

logger = logging.getLogger("wa_app")

DIST = Path(__file__).resolve().parents[2] / "web" / "dist"


class SpaFiles(StaticFiles):
    """Static files with a fallback to index.html for client-side routes. Files under assets/ carry a content hash in
    their name, so a browser keeps them for good; everything else is asked for again (a 304 when unchanged)."""

    async def get_response(self, path: str, scope: Scope) -> Response:
        cache = "public, max-age=31536000, immutable" if Path(path).parts[:1] == ("assets",) else "no-cache"
        try:
            response = await super().get_response(path, scope)
        except HTTPException as exc:
            if exc.status_code != 404:
                raise
            response = await super().get_response("index.html", scope)
            cache = "no-cache"  # a missing asset answers with the page: never keep that under the asset's name
        response.headers["Cache-Control"] = cache
        return response


def _log_worker_end(task: "asyncio.Task[None]") -> None:
    """A background worker only ends when cancelled; anything else is a bug worth a line (type and traceback, no
    text: exception messages may quote chat content)."""
    if task.cancelled():
        return
    exc = task.exception()
    if exc is not None:
        logger.error(
            "%s stopped unexpectedly (%s)\n%s",
            task.get_name(),
            type(exc).__name__,
            "\n".join(f"  {f.filename}:{f.lineno} in {f.name}" for f in traceback.extract_tb(exc.__traceback__)),
        )


async def _index_backfill(indexer: search.Indexer) -> None:
    """Index the store's existing messages one batch at a time (live events queue between batches), then catch up on
    edits and revokes made while the app was down. A failure is logged and retried at the next start."""
    try:
        while await asyncio.to_thread(indexer.backfill_step):
            pass
        await asyncio.to_thread(indexer.reconcile_now)
    except asyncio.CancelledError:
        raise
    except Exception as exc:  # the type only: errors may quote chat text
        logger.warning("search backfill stopped (%s)", type(exc).__name__)


def create_app(settings: Settings, dist: Path = DIST) -> Starlette:
    conn = appdb.connect(settings)

    async def api_not_found(request: Request) -> Response:
        return JSONResponse({"error": "Not found"}, status_code=404)

    hub = live.Hub()

    def _session_alive(hashed: str) -> bool:
        with appdb.db_lock:
            return auth.session_hash_valid(conn, hashed)

    poller = live.Poller(settings)
    worker = DraftWorker(settings, hub, appconn=conn)
    poller.on_events.append(worker.on_events)
    notifier = notify.Notifier(settings, conn, hub)
    poller.on_events.append(notifier.on_events)
    reminder = reminders.Reminders(settings, conn, hub)
    indexer = search.Indexer(settings, conn)
    poller.on_events.append(indexer.on_events)
    backfill = history.BackfillQueue(mcp_lib.start_history_backfill, mcp_lib.history_backfill_status)

    @contextlib.asynccontextmanager
    async def lifespan(app: Starlette):  # noqa: ANN202
        queue: history.BackfillQueue = app.state.backfill
        sending.sweep_stale_uploads()
        draft_task = asyncio.create_task(worker.run(), name="draft worker")
        draft_task.add_done_callback(_log_worker_end)
        backfill_task = asyncio.create_task(queue.run(), name="history backfill queue")
        backfill_task.add_done_callback(_log_worker_end)
        reminder_task = asyncio.create_task(reminder.run(), name="reminders")
        reminder_task.add_done_callback(_log_worker_end)
        index_task = asyncio.create_task(_index_backfill(indexer), name="search backfill")
        index_task.add_done_callback(_log_worker_end)
        try:
            async with live.running(poller, hub):
                yield
        finally:
            queue.stop()
            backfill_task.cancel()
            with contextlib.suppress(asyncio.CancelledError):
                await backfill_task
            reminder_task.cancel()
            with contextlib.suppress(asyncio.CancelledError):
                await reminder_task
            index_task.cancel()
            with contextlib.suppress(asyncio.CancelledError):
                await index_task
            draft_task.cancel()
            with contextlib.suppress(asyncio.CancelledError):
                await draft_task
            worker.close()
            notifier.close()
            indexer.close()
        # Under uvicorn the real work is timeout_graceful_shutdown (it waits for streams before lifespan shutdown).
        hub.close()

    routes: list[Route | Mount] = [
        *live.routes(hub, _session_alive, auth.COOKIES),
        *api.routes(conn, settings, worker, indexer),
        *agent_api.routes(conn, settings, worker),
    ]
    routes.append(Route("/api/{rest:path}", api_not_found))
    if dist.is_dir():
        routes.append(Mount("/", SpaFiles(directory=dist, html=True)))
    else:

        async def no_build(request: Request) -> Response:
            return JSONResponse({"error": "Web build missing (run pnpm build in wa-app/web)"}, status_code=503)

        routes.append(Route("/{rest:path}", no_build))
    app = Starlette(
        routes=routes,
        middleware=[
            # Text only: event streams, pictures, audio and video are left alone, and so are the documents people send.
            Middleware(
                GZipMiddleware,
                minimum_size=1000,
                compresslevel=5,
                exclude_content_types=(*DEFAULT_EXCLUDED_CONTENT_TYPES, "application/pdf", "application/octet-stream"),
            ),
            Middleware(SecurityHeadersMiddleware),
            Middleware(
                AuthMiddleware, conn=conn, agent_token=settings.agent_token, secure_cookies=settings.secure_cookies
            ),
        ],
        lifespan=lifespan,
    )
    app.state.backfill = backfill
    app.state.draft_worker = worker
    return app


def run() -> None:
    logging.basicConfig(level=logging.INFO, format="%(asctime)s %(name)s %(levelname)s %(message)s")
    settings = config.load()
    logger.info(
        "wa-app on %s:%s, store %s, data %s", settings.host, settings.port, settings.store_path, settings.data_dir
    )
    uvicorn.run(
        create_app(settings), host=settings.host, port=settings.port, log_level="info", timeout_graceful_shutdown=3
    )
