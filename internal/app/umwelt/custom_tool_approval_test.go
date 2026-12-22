package umwelt

import (
	"fmt"
	"testing"

	"crdx.org/oh/internal/app/tr"
	"crdx.org/oh/pkg/question"
)

func TestACustomToolQuestionNamesTheToolAndShowsItsDetail(t *testing.T) {
	broker := question.NewBroker()
	t.Cleanup(broker.Open())
	result := make(chan error, 1)
	go func() {
		result <- customToolApproval("commit").confirmCustomTool(t.Context(), broker, "", "message: Drop krea\npatch: /tmp/krea.patch", approvalLimit)
	}()
	<-broker.Changes()

	request := broker.Current()
	if request == nil {
		t.Fatal("the custom tool asked no question")
	}
	if asked := request.Question; asked.Label != fmt.Sprintf(tr.CustomToolQuestion, "commit") ||
		asked.Detail != "message: Drop krea\npatch: /tmp/krea.patch" || asked.Key != "tool:commit" {
		t.Errorf("got question %+v", asked)
	}
	request.Choose(onceApprovalIndex)
	if err := <-result; err != nil {
		t.Errorf("the approved tool was refused: %v", err)
	}
}

func TestAToolRequestAsksWithTheToolsOwnWordsAndCanBeDenied(t *testing.T) {
	broker := question.NewBroker()
	t.Cleanup(broker.Open())
	result := make(chan error, 1)
	go func() {
		result <- customToolApproval("remember").confirmCustomTool(t.Context(), broker, "Add to global memory?", "\nNew fact", approvalLimit)
	}()
	<-broker.Changes()

	request := broker.Current()
	if request == nil {
		t.Fatal("the tool request asked no question")
	}
	if asked := request.Question; asked.Label != "Add to global memory?" || asked.Detail != "New fact" || asked.Key != "tool:remember" {
		t.Errorf("got question %+v", asked)
	}
	request.Choose(denyApprovalIndex)
	if err := <-result; err == nil || err.Error() != "The tool call did not run (user denied it)." {
		t.Errorf("got %v", err)
	}
}

func TestAToolRequestOfControlCharactersKeepsTheToolsOwnQuestion(t *testing.T) {
	broker := question.NewBroker()
	t.Cleanup(broker.Open())
	result := make(chan error, 1)
	go func() {
		result <- customToolApproval("remember").confirmCustomTool(t.Context(), broker, "\x1b[31m", "\n", approvalLimit)
	}()
	<-broker.Changes()

	asked := broker.Current()
	if asked == nil {
		t.Fatal("the tool request asked no question")
	}
	if asked.Question.Label != fmt.Sprintf(tr.CustomToolQuestion, "remember") || asked.Question.Detail != "" {
		t.Errorf("got question %+v", asked.Question)
	}
	asked.Choose(onceApprovalIndex)
	if err := <-result; err != nil {
		t.Errorf("got %v", err)
	}
}
