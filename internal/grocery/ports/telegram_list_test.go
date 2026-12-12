package ports

import (
	"strings"
	"testing"

	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"
	"github.com/noodlensk/shopping-list/internal/grocery/domain/list"
)

const (
	milk  = "Молоко"
	bread = "Хлеб"
)

type btn struct{ text, data string }

func buttons(t *testing.T, kb *tgbotapi.InlineKeyboardMarkup) []btn {
	t.Helper()

	var res []btn

	for _, row := range kb.InlineKeyboard {
		if len(row) != 1 {
			t.Fatalf("row has %d buttons, want 1", len(row))
		}

		res = append(res, btn{row[0].Text, *row[0].CallbackData})
	}

	return res
}

func TestRenderList(t *testing.T) {
	t.Parallel()

	text, kb := renderList([]list.Item{{Name: milk}, {Name: bread}, {Name: "Яйца", Bought: true}}, "")
	if text != "🛒 Купить: 2" {
		t.Fatalf("text = %q", text)
	}

	want := []btn{
		{milk, "t:" + callbackID(milk)},
		{bread, "t:" + callbackID(bread)},
		{"✅ Яйца", "t:" + callbackID("Яйца")},
		{"🧹 Убрать купленные", "c"},
	}

	got := buttons(t, kb)
	if len(got) != len(want) {
		t.Fatalf("buttons = %v, want %v", got, want)
	}

	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("button %d = %v, want %v", i, got[i], want[i])
		}
	}
}

func TestRenderListNoBought(t *testing.T) {
	t.Parallel()

	_, kb := renderList([]list.Item{{Name: bread}}, "")
	if got := buttons(t, kb); len(got) != 1 || got[0].text != bread {
		t.Fatalf("buttons = %v, want only Хлеб", got)
	}
}

func TestRenderListEmpty(t *testing.T) {
	t.Parallel()

	text, kb := renderList(nil, "")
	if text != "🛒 Список пуст" || kb != nil {
		t.Fatalf("got %q, %v; want empty text, nil keyboard", text, kb)
	}
}

func TestRenderListNote(t *testing.T) {
	t.Parallel()

	text, _ := renderList([]list.Item{{Name: bread}}, "«Хлеб» уже в списке")
	if text != "«Хлеб» уже в списке\n\n🛒 Купить: 1" {
		t.Fatalf("text = %q", text)
	}
}

func TestCallbackDataFits(t *testing.T) {
	t.Parallel()

	if data := "t:" + callbackID(strings.Repeat("Сгущёнка", 8)); len(data) > 64 {
		t.Fatalf("callback data %d bytes, want <= 64", len(data))
	}
}

func TestFindByName(t *testing.T) {
	t.Parallel()

	items := []list.Item{{Name: milk}}

	if it, ok := findByName(items, " молоко "); !ok || it.Name != milk {
		t.Fatalf("findByName(\" молоко \") = %v, %v", it, ok)
	}

	if _, ok := findByName(items, "кефир"); ok {
		t.Fatal("findByName(кефир) found something")
	}
}

func TestFindByCallbackID(t *testing.T) {
	t.Parallel()

	items := []list.Item{{Name: milk}, {Name: bread, Bought: true}}

	if it, ok := findByCallbackID(items, callbackID(bread)); !ok || it.Name != bread {
		t.Fatalf("hit = %v, %v", it, ok)
	}

	if _, ok := findByCallbackID(items, "deadbeef"); ok {
		t.Fatal("unknown id found something")
	}
}
