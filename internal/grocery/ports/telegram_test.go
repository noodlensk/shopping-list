package ports

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/boltdb/bolt"
	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"
	"github.com/noodlensk/shopping-list/internal/grocery/adapters"
	"github.com/noodlensk/shopping-list/internal/grocery/service"
	"go.uber.org/zap"
)

// fakeBotAPI records what the bot sends. Every sent message gets id 100.
type fakeBotAPI struct {
	mu          sync.Mutex
	calls       []string // method, text and reply markup
	failRemoval bool
}

func (f *fakeBotAPI) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	method := path.Base(r.URL.Path)
	markup := r.FormValue("reply_markup")

	if method == "getMe" {
		_, _ = w.Write([]byte(`{"ok":true,"result":{"id":1,"is_bot":true,"username":"bot"}}`))

		return
	}

	f.mu.Lock()
	defer f.mu.Unlock()

	f.calls = append(f.calls, strings.TrimSpace(method+" "+r.FormValue("message_id")+" "+r.FormValue("text")+" "+markup))

	if f.failRemoval && strings.Contains(markup, "remove_keyboard") {
		_, _ = w.Write([]byte(`{"ok":false,"error_code":500,"description":"no"}`))

		return
	}

	if method == "sendMessage" || method == "editMessageText" {
		_, _ = w.Write([]byte(`{"ok":true,"result":{"message_id":100,"chat":{"id":1}}}`))

		return
	}

	_, _ = w.Write([]byte(`{"ok":true,"result":true}`))
}

func (f *fakeBotAPI) take() []string {
	f.mu.Lock()
	defer f.mu.Unlock()

	calls := f.calls
	f.calls = nil

	return calls
}

func newTestTelegram(t *testing.T, api *fakeBotAPI) telegram {
	t.Helper()

	srv := httptest.NewServer(api)
	t.Cleanup(srv.Close)

	bot, err := tgbotapi.NewBotAPIWithAPIEndpoint("token", srv.URL+"/bot%s/%s")
	db, dbErr := bolt.Open(filepath.Join(t.TempDir(), "test.db"), 0o600, nil)

	if err := errors.Join(err, dbErr); err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() { _ = db.Close() })

	application, err := service.NewApplication(db)
	lists, listsErr := adapters.NewTelegramListsBoltDB(db)

	if err := errors.Join(err, listsErr); err != nil {
		t.Fatal(err)
	}

	return telegram{bot: bot, app: application, lists: lists, logger: zap.NewNop().Sugar()}
}

func TestOldKeyboardIsRemovedOnceAtStart(t *testing.T) {
	t.Parallel()

	api := &fakeBotAPI{}
	tg := newTestTelegram(t, api)

	if err := tg.lists.Set(1, 7); err != nil {
		t.Fatal(err)
	}

	tg.removeOldKeyboards()

	// No "selective", which would remove it for nobody, and message 100 is never deleted.
	want := []string{
		`sendMessage  Список теперь в одном сообщении ⬇️ {"remove_keyboard":true}`,
		`sendMessage  🛒 Список пуст`,
		`deleteMessage 7`,
	}
	if got := api.take(); !slices.Equal(got, want) {
		t.Fatalf("calls = %q, want %q", got, want)
	}

	tg.removeOldKeyboards()

	if got := api.take(); len(got) != 0 {
		t.Fatalf("second start sent %q", got)
	}
}

func TestListIsPostedWhenKeyboardRemovalFails(t *testing.T) {
	t.Parallel()

	api := &fakeBotAPI{failRemoval: true}
	tg := newTestTelegram(t, api)

	if err := tg.repost(1, ""); err != nil {
		t.Fatal(err)
	}

	if got := api.take(); len(got) != 2 || got[1] != "sendMessage  🛒 Список пуст" {
		t.Fatalf("calls = %q, want a failed removal and the list", got)
	}

	if done, err := tg.lists.KeyboardRemoved(1); err != nil || done {
		t.Fatalf("KeyboardRemoved = %v, %v; want it tried again later", done, err)
	}
}

func TestChangesFromElsewhereRefreshTheList(t *testing.T) {
	t.Parallel()

	api := &fakeBotAPI{}
	tg := newTestTelegram(t, api)

	if err := tg.lists.Set(1, 7); err != nil {
		t.Fatal(err)
	}

	updates, refresh := make(chan tgbotapi.Update), make(chan struct{})
	done := make(chan struct{})

	go func() {
		defer close(done)
		tg.loop(updates, refresh, nil)
	}()

	refresh <- struct{}{}

	close(updates)
	<-done

	if got := api.take(); !slices.Equal(got, []string{"editMessageText 7 🛒 Список пуст"}) {
		t.Fatalf("calls = %q", got)
	}
}

func TestAskingForARefreshNeverWaits(t *testing.T) {
	t.Parallel()

	r := NewRefresh()
	for range 3 { // nobody reads
		r.Ask()
	}

	if len(r) != 1 {
		t.Fatalf("%d refreshes waiting, want 1", len(r))
	}
}
