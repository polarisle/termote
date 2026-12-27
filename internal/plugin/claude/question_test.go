package claude

import "testing"

const multiSelectScreen = `some earlier output

  ←  ☐ Color  ☐ Toppings  ✔ Submit  →
  Which toppings?
  ❯ 1. [ ] Cheese
         dairy
    2. [✔] Olives
    3. [ ] Type something
       Submit
  ─────────────
    4. Chat about this
  Enter to select · Tab/Arrow keys to navigate · Esc to cancel
`

const singleSelectScreen = `  Ask · Pick a color
  Which color?
  ❯ 1. Red
    2. Green
    3. Type something
  Enter to select · Esc to cancel
`

const plainScreen = `➜  termote git:(main) ✗
`

func TestParseQuestionMultiSelect(t *testing.T) {
	q := ParseQuestion(multiSelectScreen)
	if q == nil {
		t.Fatal("expected a question")
	}
	if len(q.Tabs) != 2 || q.Tabs[0].Label != "Color" || q.Tabs[1].Label != "Toppings" {
		t.Fatalf("tabs: %+v", q.Tabs)
	}
	if !q.SubmitTab {
		t.Fatal("submitTab should be true")
	}
	if q.Prompt != "Which toppings?" {
		t.Fatalf("prompt: %q", q.Prompt)
	}
	if !q.MultiSelect {
		t.Fatal("should be multiSelect")
	}
	if len(q.Options) != 2 || q.Options[0].Label != "Cheese" || q.Options[0].Detail != "dairy" {
		t.Fatalf("options: %+v", q.Options)
	}
	if !q.Options[1].Checked || q.Options[0].Checked {
		t.Fatalf("checked: %+v", q.Options)
	}
	if q.Other == nil || q.Other.Key != "3" || q.Other.Text != "" {
		t.Fatalf("other: %+v", q.Other)
	}
	if q.Submit != "Submit" {
		t.Fatalf("submit row: %q", q.Submit)
	}
	if q.Chat == nil {
		t.Fatal("chat row expected")
	}
	if q.Cursor != "option:0" {
		t.Fatalf("cursor: %q", q.Cursor)
	}
}

func TestParseQuestionSingle(t *testing.T) {
	q := ParseQuestion(singleSelectScreen)
	if q == nil {
		t.Fatal("expected a question")
	}
	if len(q.Tabs) != 1 || q.Tabs[0].Label != "Pick a color" {
		t.Fatalf("tabs: %+v", q.Tabs)
	}
	if q.MultiSelect {
		t.Fatal("should be single select")
	}
	if len(q.Options) != 2 || q.Options[0].Label != "Red" {
		t.Fatalf("options: %+v", q.Options)
	}
	if q.Other == nil || q.Other.Key != "3" {
		t.Fatalf("other: %+v", q.Other)
	}
	if q.Cursor != "option:0" {
		t.Fatalf("cursor: %q", q.Cursor)
	}
}

func TestParseQuestionNone(t *testing.T) {
	if q := ParseQuestion(plainScreen); q != nil {
		t.Fatalf("expected nil, got %+v", q)
	}
	if q := ParseQuestion(""); q != nil {
		t.Fatalf("expected nil for empty")
	}
}
