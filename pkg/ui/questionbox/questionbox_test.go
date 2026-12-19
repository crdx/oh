package questionbox

import (
	"reflect"
	"slices"
	"strings"
	"testing"

	"crdx.org/oh/pkg/question"
	"crdx.org/oh/pkg/ui/style"
)

func lastRow(rows []string) string {
	return rows[len(rows)-1]
}

func plainRows(rows []string) []string {
	plain := make([]string, 0, len(rows))
	for _, row := range rows {
		plain = append(plain, style.Plain(row))
	}

	return plain
}

func TestAConfirmationDrawsItsLabelDetailAndOptions(t *testing.T) {
	question := question.Confirmation{
		Label:    "Run this command in the sandbox with host networking?",
		Detail:   "curl example.com",
		Language: "bash",
	}.Question()

	rows := plainRows(Render(question, View{Cursor: question.DefaultIndex(), Focus: -1}, 80, Decoration{}))

	want := []string{
		"Run this command in the sandbox with host networking?",
		"",
		"$ curl example.com",
		"",
		"[Yes]  No ",
	}
	if len(rows) != len(want) {
		t.Fatalf("got %d rows %q, want %d", len(rows), rows, len(want))
	}
	for index, row := range want {
		if rows[index] != row {
			t.Errorf("got row %d as %q, want %q", index, rows[index], row)
		}
	}
}

func TestAConfirmationDrawsItsIntentUnderItsLabel(t *testing.T) {
	question := question.Confirmation{
		Label:    "Run this command in the sandbox with host networking?",
		Intent:   "fetch the example\npage to check it\x1b[31m answers",
		Detail:   "curl example.com",
		Language: "bash",
	}.Question()

	rows := plainRows(Render(question, View{Cursor: question.DefaultIndex(), Focus: -1}, 30, Decoration{}))

	want := []string{
		"Run this command in the",
		"sandbox with host networking?",
		"fetch the example page to",
		"check it answers",
		"",
		"$ curl example.com",
		"",
		"[Yes]  No ",
	}
	if !slices.Equal(rows, want) {
		t.Errorf("got rows %q, want %q", rows, want)
	}
	if pinned := PinnedRows(question, 30); pinned != 5 {
		t.Errorf("got %d pinned rows, want the label, the intent, and the blank beneath them", pinned)
	}
}

func TestAQuestionDrawsNothingButItsLabelAndOptions(t *testing.T) {
	question := question.Confirmation{Label: "Continue?"}.Question()

	rows := plainRows(Render(question, View{Cursor: 0, Focus: -1}, 80, Decoration{}))

	if len(rows) != 3 {
		t.Fatalf("got %d rows %q, want a label, a blank row and its options", len(rows), rows)
	}
	if rows[1] != "" {
		t.Errorf("got %q between the label and the options, want a blank row", rows[1])
	}
	if strings.Contains(rows[2], "cancels in") {
		t.Errorf("got options row %q, want the countdown to head the frame instead", rows[1])
	}
}

func TestACommandIsMarkedTheWayTheToolMarksIt(t *testing.T) {
	question := question.Confirmation{
		Label:    "Continue?",
		Detail:   "curl example.com",
		Language: "bash",
	}.Question()

	detail := Render(question, View{Cursor: 0, Focus: -1}, 80, Decoration{})[2]

	if !strings.HasPrefix(style.Plain(detail), "$ curl") {
		t.Errorf("got detail %q, want the shell mark the tool uses", style.Plain(detail))
	}
	if !strings.HasPrefix(detail, style.Shell("$")) {
		t.Errorf("got detail %q, want the mark painted as the tool paints it", detail)
	}
}

func TestACommandMarkFollowsTheToolTheme(t *testing.T) {
	theme := style.DefaultTheme()
	theme.Tool["bash"] = style.ToolEntry{Default: style.ToolAppearance{Name: "fire"}}
	t.Cleanup(style.ApplyTheme(theme))
	question := question.Confirmation{
		Label:    "Continue?",
		Detail:   "curl example.com",
		Language: "bash",
	}.Question()

	detail := Render(question, View{Cursor: 0, Focus: -1}, 80, Decoration{})[2]

	if !strings.HasPrefix(style.Plain(detail), "fire curl") {
		t.Errorf("got detail %q, want the themed shell mark", style.Plain(detail))
	}
}

func TestALongDetailIsWrappedUnderItsGutter(t *testing.T) {
	question := question.Confirmation{
		Label:  "Continue?",
		Detail: strings.Repeat("word ", 12),
	}.Question()

	rows := plainRows(Render(question, View{Cursor: 0, Focus: -1}, 30, Decoration{}))

	for _, row := range rows {
		if style.Width(row) > 30 {
			t.Errorf("row %q is wider than the room it was given", row)
		}
	}
	if !strings.HasPrefix(rows[2], "❯ ") {
		t.Errorf("got first detail row %q, want it under a gutter", rows[2])
	}
	if !strings.HasPrefix(rows[3], "  ") || strings.Contains(rows[3], "❯") {
		t.Errorf("got continued detail row %q, want it aligned under the first", rows[3])
	}
}

func TestTheChosenOptionIsTheOnlyOnePainted(t *testing.T) {
	question := question.Choice{Label: "Which one?", Labels: []string{"first", "second"}}.Question()

	options := lastRow(Render(question, View{Cursor: 1, Focus: -1}, 80, Decoration{}))

	if !strings.Contains(style.Plain(options), "1 first") {
		t.Errorf("got options %q, want numbered labels", style.Plain(options))
	}
	if strings.Contains(options, style.ChosenRow("[1 first]")) {
		t.Error("an option nobody rests on was painted as chosen")
	}
	if !strings.Contains(options, style.ChosenRow("[2 second]")) {
		t.Error("the option the cursor rests on kept neither its number nor its paint")
	}
}

func TestOnlyTheBracketsMoveBetweenOptions(t *testing.T) {
	question := question.Confirmation{Label: "Continue?"}.Question()

	for name, test := range map[string]struct {
		cursor int
		want   string
	}{
		"resting on yes": {cursor: 0, want: "[Yes]  No"},
		"resting on no":  {cursor: 1, want: "Yes  [No]"},
	} {
		t.Run(name, func(t *testing.T) {
			options := style.Plain(lastRow(Render(question, View{Cursor: test.cursor, Focus: -1}, 80, Decoration{})))
			if strings.TrimSpace(options) != test.want {
				t.Errorf("got options %q, want %q", strings.TrimSpace(options), test.want)
			}
		})
	}
}

func TestAnOptionWithoutAKeyStandsAlone(t *testing.T) {
	question := question.Question{Options: []question.Option{{Label: "carry on"}, {Label: "stop"}}}

	options := style.Plain(lastRow(Render(question, View{Cursor: 1, Focus: -1}, 80, Decoration{})))

	if strings.TrimSpace(options) != "carry on  [stop]" {
		t.Errorf("got options %q, want bare labels but for the brackets", options)
	}
}

func TestWideCallerDefinedOptionsKeepTheSelectionVisible(t *testing.T) {
	prompt := question.Question{Options: []question.Option{
		{Label: "First choice"},
		{Label: "Second choice"},
		{Label: "Third choice"},
	}}
	options := style.Plain(lastRow(Render(prompt, View{Cursor: 2, Focus: -1}, 24, Decoration{})))
	if !strings.Contains(options, "[Third choice]") || !strings.Contains(options, "←/→") || style.Width(options) > 24 {
		t.Fatalf("the selected caller-defined option is not visible: %q", options)
	}
}

func TestAFormDrawsItsFieldsWithTheFocusAndCaret(t *testing.T) {
	form := question.Question{
		Label: "Commit onto main?",
		Fields: []question.Field{
			{Name: "Subject", Value: "Drop krea", Kind: question.FieldInput},
			{Name: "Body", Value: "Remove the tool.\nNothing uses it.", Kind: question.FieldEditor},
			{Value: " krea | 61 ---"},
		},
		Options: []question.Option{{Label: "Deny"}, {Label: "Allow"}},
	}

	unfocused := plainRows(Render(form, View{Cursor: 1, Focus: -1}, 80, Decoration{}))
	want := []string{
		"Commit onto main?",
		"",
		"Subject: Drop krea",
		"Body:",
		"❯ Remove the tool.",
		"  Nothing uses it.",
		"",
		"❯  krea | 61 ---",
		"",
		" Deny  [Allow]  tab to edit",
	}
	if !reflect.DeepEqual(unfocused, want) {
		t.Errorf("got\n%s\nwant\n%s", strings.Join(unfocused, "\n"), strings.Join(want, "\n"))
	}

	focused := Render(form, View{Cursor: 1, Focus: 0, Caret: 5}, 80, Decoration{})
	if !strings.Contains(focused[2], style.Caret("k")) || style.Plain(focused[2]) != "Subject: Drop krea" {
		t.Errorf("got subject row %q", focused[2])
	}
	if last := style.Plain(focused[len(focused)-1]); strings.Contains(last, "tab to edit") {
		t.Errorf("got choices %q while a field has the focus", last)
	}
	if last := style.Plain(lastRow(Render(form, View{Cursor: 1, Focus: 1}, 80, Decoration{}))); !strings.HasSuffix(last, "^G to edit") {
		t.Errorf("got choices %q while the editor field has the focus", last)
	}
}
