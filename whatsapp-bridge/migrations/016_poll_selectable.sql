-- Migration 016: How many options one person may pick on a poll
-- Target: store/messages.db
-- Date: 2026-12-29
-- Backward compatible: YES (adds a nullable column)
--
-- NULL for polls stored before this; 0 means no limit, as in the poll message itself.
-- Mirrors the selectable_count entry in runMigrations, which the bridge runs at startup.

ALTER TABLE poll_options ADD COLUMN selectable_count INTEGER;
