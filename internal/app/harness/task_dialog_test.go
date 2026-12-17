package harness

import (
	"context"
	"testing"
	"testing/synctest"

	"crdx.org/oh/internal/app/call"
	"crdx.org/oh/pkg/tasks"
	"crdx.org/oh/pkg/tool"
)

func TestTheTasksDialogCanListForegroundCalls(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		manager := tasks.New(t.Context())
		defer manager.Close()
		snapshot, err := manager.Start(t.Context(), "", "bash", false, false, func(context.Context) (tool.ToolCallResult, error) {
			return tool.ToolCallResult{Output: "done"}, nil
		}, nil)
		if err != nil {
			t.Fatal(err)
		}
		if _, _, err := manager.WaitOrDetach(t.Context(), snapshot.ID); err != nil {
			t.Fatal(err)
		}
		synctest.Wait()

		managed := managedTasks(t.Context(), manager, func(tasks.Snapshot) call.Label { return call.Label{} })
		if listed := managed.List(); len(listed) != 0 {
			t.Errorf("the tasks dialog listed a foreground call by default: %+v", listed)
		}
		if listed := managed.ListAll(); len(listed) != 1 || listed[0].ID != snapshot.ID {
			t.Errorf("the foreground key has no foreground call to show: %+v", listed)
		}
	})
}
