package forwardedPorts

import (
	"strconv"

	"crdx.org/oh/internal/app/link"
	"crdx.org/oh/internal/app/portgrant"
	"crdx.org/oh/internal/app/segment"
	"crdx.org/oh/internal/app/segment/fit"
	"crdx.org/oh/pkg/tasks"
	"crdx.org/oh/pkg/ui/style"
)

type Routes struct {
	GetRoutes    func() []portgrant.Route
	GetTaskState func(name string) tasks.State
	Hostname     string
}

type state struct {
	routes Routes
}

func New(routes Routes) segment.Factory {
	return func(options segment.Options) (segment.Segment, error) {
		if err := options.Read(&struct{}{}); err != nil {
			return nil, err
		}
		return state{routes: routes}, nil
	}
}

func (self state) Render(context segment.Context) string {
	ladder := self.BuildLadder(context)
	if len(ladder) == 0 {
		return ""
	}

	return ladder[0]
}

func (self state) BuildLadder(segment.Context) []string {
	return fit.ShowParts(self.getParts())
}

func (self state) getParts() []string {
	var parts []string
	for _, route := range self.routes.GetRoutes() {
		port := route.Port
		portName := strconv.Itoa(int(port))
		text := style.Normal(portName)
		if route.TaskName != "" {
			text = renderTaskState(self.findTaskState(route.TaskName), route.TaskName) + style.Dim(":"+portName)
		}
		parts = append(parts, link.RenderURL(text, portgrant.FormatURL(self.routes.Hostname, port)))
	}

	return parts
}

func (self state) findTaskState(name string) tasks.State {
	if self.routes.GetTaskState == nil {
		return ""
	}
	return self.routes.GetTaskState(name)
}

func renderTaskState(state tasks.State, text string) string {
	switch state {
	case tasks.Queued, tasks.Running:
		return style.Info(text)
	case tasks.Stopping:
		return style.Change(text)
	case tasks.Failed, tasks.TimedOut:
		return style.Failure(text)
	case tasks.Done, tasks.Stopped:
		return style.Dim(text)
	}

	return style.Dim(text)
}
