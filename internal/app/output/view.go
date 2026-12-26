package output

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"crdx.org/oh/internal/app/tr"
)

type ViewPart uint16

const (
	UserPart ViewPart = 1 << iota
	AnswerPart
	ReasoningPart
	ToolPart
	TaskPart
	SubagentPart
	CommandPart
	NoticePart
	FailurePart
)

const everyPart = FailurePart<<1 - 1

var viewParts = map[string]ViewPart{
	"user":      UserPart,
	"answer":    AnswerPart,
	"reasoning": ReasoningPart,
	"tool":      ToolPart,
	"task":      TaskPart,
	"subagent":  SubagentPart,
	"command":   CommandPart,
	"notice":    NoticePart,
	"failure":   FailurePart,
}

const FullViewName = "full"

type View struct {
	Name      string
	parts     ViewPart
	icon      string
	isDefault bool
}

func NewView(name string, partNames []string) (View, error) {
	view := View{Name: name}

	for _, partName := range partNames {
		part, isKnown := viewParts[partName]
		if !isKnown {
			return View{}, fmt.Errorf(tr.ViewPartUnknown, name, partName, describeViewParts())
		}
		if view.parts&part != 0 {
			return View{}, fmt.Errorf(tr.ViewPartRepeat, name, partName)
		}

		view.parts |= part
	}

	return view, nil
}

func BuildFullView(name string) View {
	return View{Name: name, parts: everyPart}
}

func (self View) Shows(part ViewPart) bool {
	return self.parts&part != 0
}

func (self View) ShowsTheSameAs(other View) bool {
	return self.parts == other.parts
}

func (self View) ShowsEverything() bool {
	return self.parts == everyPart
}

func (self View) IsDefault() bool {
	return self.isDefault
}

func (self View) GetIcon() string {
	return self.icon
}

type Views []View

func (self *Views) UnmarshalTOML(value any) error {
	entries, err := parseViewEntries(value)
	if err != nil {
		return err
	}
	views := make(Views, 0, len(entries))
	for _, entry := range entries {
		view, err := parseView(entry)
		if err != nil {
			return err
		}
		if slices.ContainsFunc(views, func(other View) bool { return other.Name == view.Name }) {
			return fmt.Errorf(tr.ViewNameRepeat, view.Name)
		}
		if at := slices.IndexFunc(views, View.IsDefault); at >= 0 && view.isDefault {
			return fmt.Errorf(tr.ViewDefaultRepeat, views[at].Name, view.Name)
		}

		views = append(views, view)
	}

	*self = views

	return nil
}

func parseViewEntries(value any) ([]map[string]any, error) {
	switch entries := value.(type) {
	case []map[string]any:
		return entries, nil
	case []any:
		tables := make([]map[string]any, 0, len(entries))
		for _, entry := range entries {
			table, isTable := entry.(map[string]any)
			if !isTable {
				return nil, errors.New(tr.ViewNotTable)
			}

			tables = append(tables, table)
		}

		return tables, nil
	default:
		return nil, errors.New(tr.ViewsNotList)
	}
}

func parseView(entry map[string]any) (View, error) {
	name, isText := entry["name"].(string)
	if !isText || name == "" {
		return View{}, errors.New(tr.ViewNameMissing)
	}
	for key := range entry {
		if key != "name" && key != "show" && key != "icon" && key != "default" {
			return View{}, fmt.Errorf(tr.ViewKeyUnknown, name, key)
		}
	}

	isDefault := false
	if setting, isSet := entry["default"]; isSet {
		isDefault, isSet = setting.(bool)
		if !isSet {
			return View{}, fmt.Errorf(tr.ViewDefaultNotBool, name)
		}
	}

	icon := ""
	if setting, isSet := entry["icon"]; isSet {
		icon, isSet = setting.(string)
		if !isSet {
			return View{}, fmt.Errorf(tr.ViewIconNotText, name)
		}
	}

	view, err := parseShownParts(name, entry)
	view.icon = icon
	view.isDefault = isDefault

	return view, err
}

func parseShownParts(name string, entry map[string]any) (View, error) {
	showList, isShowing := entry["show"]
	if !isShowing {
		return BuildFullView(name), nil
	}

	list, isList := showList.([]any)
	if !isList {
		return View{}, fmt.Errorf(tr.ViewShowNotList, name, describeViewParts())
	}

	partNames := make([]string, 0, len(list))
	for _, item := range list {
		partName, isText := item.(string)
		if !isText {
			return View{}, fmt.Errorf(tr.ViewShowNotList, name, describeViewParts())
		}

		partNames = append(partNames, partName)
	}

	return NewView(name, partNames)
}

func describeViewParts() string {
	return fmt.Sprintf(tr.ViewPartNames, strings.Join(slices.Sorted(maps.Keys(viewParts)), ", "))
}
