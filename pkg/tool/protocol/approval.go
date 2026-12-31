package protocol

import (
	"errors"
	"fmt"
	"io"
)

type Field struct {
	Name       string `json:"name"`
	Value      string `json:"value"`
	IsEditable bool   `json:"editable,omitempty"`
	IsDocument bool   `json:"document,omitempty"`
}

type Approval struct {
	Question string
	Text     string
	Fields   []Field
}

func (self Approval) BuildMessage() map[string]any {
	return map[string]any{
		KeyType:     TypeApproval,
		KeyQuestion: self.Question,
		KeyText:     self.Text,
		KeyFields:   self.Fields,
	}
}

func readApproval(message Message) (Approval, error) {
	request := Approval{Text: message.GetString(KeyText)}
	if err := message.Into(KeyQuestion, &request.Question); err != nil {
		return request, err
	}
	if _, hasFields := message[KeyFields]; hasFields {
		if err := message.Into(KeyFields, &request.Fields); err != nil {
			return request, err
		}
	}
	names := map[string]bool{}
	for _, field := range request.Fields {
		if field.Name == "" {
			return request, errors.New(NamelessField)
		}
		if names[field.Name] {
			return request, fmt.Errorf(RepeatedField, field.Name)
		}
		names[field.Name] = true
	}
	return request, nil
}

func answerApproval(
	input io.Writer,
	request Approval,
	approve func(request Approval) (map[string]string, error),
) error {
	if approve == nil {
		return errors.New(NobodyToAsk)
	}
	values, err := approve(request)
	if err != nil {
		return err
	}
	reply, err := Encode(map[string]any{KeyType: TypeApproval, KeyValues: values})
	if err != nil {
		return err
	}
	_, _ = input.Write(reply)
	return nil
}
