package toolbox

import (
	"context"
	"os"

	"crdx.org/oh/internal/file"
	"crdx.org/oh/pkg/sandbox"
	"crdx.org/oh/pkg/tool"
	"crdx.org/oh/pkg/toolbox/bash"
)

type Workspace struct {
	files     *file.Root
	snapshots *file.Snapshots
}

func NewWorkspace(root *os.Root, refuseWrite func(string) error) *Workspace {
	if root == nil {
		panic("a workspace needs an open root")
	}
	if refuseWrite == nil {
		panic("a workspace needs a write guard")
	}
	return &Workspace{files: file.New(root, refuseWrite), snapshots: file.NewSnapshots()}
}

func (self *Workspace) Rummage() []tool.Tool {
	return Rummage(self.files, self.snapshots)
}

func (self *Workspace) BuildBash(
	buildPolicy func(context.Context) (sandbox.Policy, error),
	openProxy func(ctx context.Context, command string, intent string) (string, func(), error),
	runner sandbox.Runner,
	hasNetworkChoice bool,
) tool.Tool {
	if buildPolicy == nil || runner == nil || hasNetworkChoice && openProxy == nil {
		panic("bash needs a policy, runner and proxy when the network choice is offered")
	}
	return bash.New(self.files, buildPolicy, openProxy, runner, hasNetworkChoice)
}
