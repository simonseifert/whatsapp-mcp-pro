package whatsapp

import (
	"context"
	"reflect"
	"testing"
	"time"

	"whatsapp-bridge/internal/database"

	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/proto/waAdv"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/store/sqlstore"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
	waLog "go.mau.fi/whatsmeow/util/log"
)

func TestPollCreationReadsEveryVersion(t *testing.T) {
	poll := &waE2E.PollCreationMessage{Name: new("Where?")}
	for name, msg := range map[string]*waE2E.Message{
		"v1": {PollCreationMessage: poll},
		"v2": {PollCreationMessageV2: poll},
		"v3": {PollCreationMessageV3: poll},
		"v4": {PollCreationMessageV4: &waE2E.FutureProofMessage{Message: &waE2E.Message{PollCreationMessageV3: poll}}},
		"v5": {PollCreationMessageV5: poll},
		"v6": {PollCreationMessageV6: poll},
	} {
		if got := ExtractTextContent(msg); got != "[Poll: Where?]" {
			t.Errorf("%s: content %q", name, got)
		}
	}
	if pollCreation(nil) != nil || pollCreation(&waE2E.Message{Conversation: new("hi")}) != nil {
		t.Error("a message without a poll must give none")
	}
}

func TestCheckVote(t *testing.T) {
	options := []string{"A", "B", "C"}
	for _, tt := range []struct {
		name       string
		selected   []string
		selectable int
		ok         bool
	}{
		{"one", []string{"A"}, 1, true},
		{"take back", []string{}, 1, true},
		{"too many", []string{"A", "B"}, 1, false},
		{"no limit", []string{"A", "B", "C"}, 0, true},
		{"unknown", []string{"X"}, 0, false},
		{"twice", []string{"A", "A"}, 0, false},
	} {
		if err := checkVote(options, tt.selected, tt.selectable); (err == nil) != tt.ok {
			t.Errorf("%s: %v", tt.name, err)
		}
	}
}

func pollTestDevice(t *testing.T, container *sqlstore.Container, pn, lid types.JID) *whatsmeow.Client {
	t.Helper()
	device := container.NewDevice()
	device.ID, device.LID = &pn, lid
	device.Account = &waAdv.ADVSignedDeviceIdentity{
		Details: []byte{}, AccountSignature: make([]byte, 64), AccountSignatureKey: make([]byte, 32), DeviceSignature: make([]byte, 64),
	}
	if err := container.PutDevice(context.Background(), device); err != nil {
		t.Fatalf("PutDevice: %v", err)
	}
	return whatsmeow.NewClient(device, waLog.Noop)
}

// Someone else's poll in a LID group, in the format current apps send: it is stored, and the vote
// we build can be decrypted by the poll's author, who is a separate device with its own store.
func TestVoteOnAReceivedPollIsReadableByItsAuthor(t *testing.T) {
	t.Chdir(t.TempDir())
	store, err := database.NewMessageStore()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	ctx := context.Background()
	container, err := sqlstore.New(ctx, "sqlite3", "file:"+t.TempDir()+"/t.db?_foreign_keys=on", waLog.Noop)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = container.Close() })

	myPN, myLID := types.NewJID("111111", types.DefaultUserServer), types.NewJID("911111", types.HiddenUserServer)
	herPN, herLID := types.NewJID("333333", types.DefaultUserServer), types.NewJID("933333", types.HiddenUserServer)
	mine, hers := pollTestDevice(t, container, myPN, myLID), pollTestDevice(t, container, herPN, herLID)
	c := &Client{Client: mine, logger: waLog.Noop}
	group := types.NewJID("120363000000000001", types.GroupServer)

	created := hers.BuildPollCreation("When?", []string{"Fri", "Sat", "Sun"}, 2)
	poll := &waE2E.Message{PollCreationMessageV3: created.GetPollCreationMessage(), MessageContextInfo: created.GetMessageContextInfo()}
	secret := created.GetMessageContextInfo().GetMessageSecret()
	for _, cli := range []*whatsmeow.Client{mine, hers} {
		if err := cli.Store.MsgSecrets.PutMessageSecret(ctx, group, herLID, "POLL1", secret); err != nil {
			t.Fatal(err)
		}
	}
	c.HandleMessage(store, nil, &events.Message{
		Info: types.MessageInfo{
			MessageSource: types.MessageSource{Chat: group, Sender: herLID, SenderAlt: herPN, IsGroup: true},
			ID:            "POLL1", Timestamp: time.Unix(1_800_000_000, 0),
		},
		Message: poll,
	})
	if n, err := store.GetPollSelectable("POLL1", group.String()); err != nil || n != 2 {
		t.Fatalf("selectable = %d, %v", n, err)
	}

	msg, se := c.buildVote(ctx, store, group, VoteOptions{ChatJID: group.String(), PollID: "POLL1", Options: []string{"Fri", "Sun"}})
	if se != nil {
		t.Fatalf("buildVote: %v", se)
	}
	vote, err := hers.DecryptPollVote(ctx, &events.Message{
		Info:    types.MessageInfo{MessageSource: types.MessageSource{Chat: group, Sender: myLID, IsGroup: true}, ID: "VOTE1"},
		Message: msg,
	})
	if err != nil {
		t.Fatalf("the author cannot read the vote: %v", err)
	}
	if got := matchSelectedOptions([]string{"Fri", "Sat", "Sun"}, vote.GetSelectedOptions()); !reflect.DeepEqual(got, []string{"Fri", "Sun"}) {
		t.Errorf("author reads %v", got)
	}

	for name, bad := range map[string]VoteOptions{
		"unknown poll":   {ChatJID: group.String(), PollID: "NOPE", Options: []string{"Fri"}},
		"unknown option": {ChatJID: group.String(), PollID: "POLL1", Options: []string{"Mon"}},
	} {
		if _, se := c.buildVote(ctx, store, group, bad); se == nil || se.Kind != SendErrInvalid {
			t.Errorf("%s: %v, want invalid_request", name, se)
		}
	}
}

// One person's votes arrive under a LID or a phone number depending on the device. They are one voter.
func TestVotesOfOnePersonCountOnce(t *testing.T) {
	t.Chdir(t.TempDir())
	store, err := database.NewMessageStore()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	ctx := context.Background()
	container, err := sqlstore.New(ctx, "sqlite3", "file:"+t.TempDir()+"/t.db?_foreign_keys=on", waLog.Noop)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = container.Close() })
	myPN, myLID := types.NewJID("111111", types.DefaultUserServer), types.NewJID("911111", types.HiddenUserServer)
	herPN, herLID := types.NewJID("333333", types.DefaultUserServer), types.NewJID("933333", types.HiddenUserServer)
	mine, hers := pollTestDevice(t, container, myPN, myLID), pollTestDevice(t, container, herPN, herLID)
	c := &Client{Client: mine, logger: waLog.Noop}
	group := types.NewJID("120363000000000001", types.GroupServer)
	poll := mine.BuildPollCreation("When?", []string{"Fri", "Sat"}, 1)
	secret := poll.GetMessageContextInfo().GetMessageSecret()

	for i, form := range []struct{ author, voter, alt types.JID }{{myLID, herLID, herPN}, {myPN, herPN, herLID}} {
		id := types.MessageID("POLL1")
		for _, cli := range []*whatsmeow.Client{mine, hers} {
			if err := cli.Store.MsgSecrets.PutMessageSecret(ctx, group, form.author, id, secret); err != nil {
				t.Fatal(err)
			}
		}
		if err := store.StorePollOptions(id, group.String(), []string{"Fri", "Sat"}, 1); err != nil {
			t.Fatal(err)
		}
		time.Sleep(2 * time.Millisecond) // the newer vote wins by its own timestamp
		vote, err := hers.BuildPollVote(ctx, &types.MessageInfo{
			MessageSource: types.MessageSource{Chat: group, Sender: form.author, IsGroup: true}, ID: id,
		}, []string{[]string{"Fri", "Sat"}[i]})
		if err != nil {
			t.Fatal(err)
		}
		c.resolvePollVoteContent(store, &events.Message{
			Info:    types.MessageInfo{MessageSource: types.MessageSource{Chat: group, Sender: form.voter, SenderAlt: form.alt, IsGroup: true}, ID: "V"},
			Message: vote,
		})
	}
	votes, err := store.GetPollCurrentVotes("POLL1", group.String())
	if err != nil {
		t.Fatal(err)
	}
	if len(votes) != 1 || !reflect.DeepEqual(votes[0].SelectedOptions, []string{"Sat"}) {
		t.Errorf("votes = %+v, want one voter with Sat", votes)
	}
}

// One-to-one: the bridge files the chat under the phone number, WhatsApp delivers under LIDs, and the
// poll's secret may be saved under either. The vote always leaves under our LID and must be readable.
func TestVoteInAOneToOneChatIsReadableWhicheverFormTheKeyHas(t *testing.T) {
	myPN, myLID := types.NewJID("111111", types.DefaultUserServer), types.NewJID("911111", types.HiddenUserServer)
	herPN, herLID := types.NewJID("333333", types.DefaultUserServer), types.NewJID("933333", types.HiddenUserServer)
	for name, form := range map[string]struct{ chat, sender types.JID }{
		"saved under LIDs":          {herLID, herLID},
		"saved under phone numbers": {herPN, herPN},
	} {
		t.Run(name, func(t *testing.T) {
			t.Chdir(t.TempDir())
			store, err := database.NewMessageStore()
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = store.Close() })
			ctx := context.Background()
			container, err := sqlstore.New(ctx, "sqlite3", "file:"+t.TempDir()+"/t.db?_foreign_keys=on", waLog.Noop)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = container.Close() })
			mine, hers := pollTestDevice(t, container, myPN, myLID), pollTestDevice(t, container, herPN, herLID)
			if err := mine.Store.LIDs.PutLIDMapping(ctx, herLID, herPN); err != nil {
				t.Fatal(err)
			}
			c := &Client{Client: mine, logger: waLog.Noop}

			created := hers.BuildPollCreation("When?", []string{"Fri", "Sat"}, 1)
			secret := created.GetMessageContextInfo().GetMessageSecret()
			if err := mine.Store.MsgSecrets.PutMessageSecret(ctx, form.chat, form.sender, "POLL1", secret); err != nil {
				t.Fatal(err)
			}
			if err := hers.Store.MsgSecrets.PutMessageSecret(ctx, myLID, form.sender, "POLL1", secret); err != nil {
				t.Fatal(err)
			}
			c.HandleMessage(store, nil, &events.Message{
				Info: types.MessageInfo{
					MessageSource: types.MessageSource{Chat: herLID, Sender: herLID, SenderAlt: herPN},
					ID:            "POLL1", Timestamp: time.Unix(1_800_000_000, 0),
				},
				Message: &waE2E.Message{PollCreationMessageV3: created.GetPollCreationMessage()},
			})

			msg, se := c.buildVote(ctx, store, herPN, VoteOptions{ChatJID: herPN.String(), PollID: "POLL1", Options: []string{"Sat"}})
			if se != nil {
				t.Fatalf("buildVote: %v", se)
			}
			// She made the poll, so on her side the key says "from me" and names her own message.
			key := msg.GetPollUpdateMessage().GetPollCreationMessageKey()
			key.RemoteJID, key.FromMe = new(form.sender.String()), new(false)
			vote, err := hers.DecryptPollVote(ctx, &events.Message{
				Info:    types.MessageInfo{MessageSource: types.MessageSource{Chat: myLID, Sender: myLID}, ID: "VOTE1"},
				Message: msg,
			})
			if err != nil {
				t.Fatalf("she cannot read the vote: %v", err)
			}
			if got := matchSelectedOptions([]string{"Fri", "Sat"}, vote.GetSelectedOptions()); !reflect.DeepEqual(got, []string{"Sat"}) {
				t.Errorf("she reads %v", got)
			}
		})
	}
}
