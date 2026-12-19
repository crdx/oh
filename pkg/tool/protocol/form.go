package protocol

const (
	FieldText   = "text"
	FieldInput  = "input"
	FieldEditor = "editor"
)

type Form struct {
	Title  string      `json:"title"`
	Fields []FormField `json:"fields,omitempty"`
}

type FormField struct {
	Name  string `json:"name,omitempty"`
	Kind  string `json:"kind,omitempty"`
	Label string `json:"label,omitempty"`
	Value string `json:"value,omitempty"`

	IsSubject bool `json:"-"`
}

func (self FormField) IsEditable() bool {
	return self.Kind == FieldInput || self.Kind == FieldEditor
}

func (self Form) Values() map[string]string {
	values := map[string]string{}
	for _, field := range self.Fields {
		if field.IsEditable() && field.Name != "" {
			values[field.Name] = field.Value
		}
	}
	return values
}
