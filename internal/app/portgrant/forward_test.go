package portgrant

import (
	"errors"
	"net/netip"
	"slices"
	"strings"
	"testing"

	"crdx.org/oh/pkg/agent"
	"crdx.org/oh/pkg/tasks"
)

const testHost = "127.0.0.1"

type recordingOwners struct {
	states    map[string]tasks.State
	ports     map[string]uint16
	forgotten []Route
}

func (self *recordingOwners) GetStatus(id string) (tasks.Snapshot, error) {
	state, exists := self.states[id]
	if !exists {
		return tasks.Snapshot{}, errors.New("there is no such task")
	}
	snapshot := tasks.Snapshot{ID: id, State: state}
	if port, isKnown := self.ports[id]; isKnown {
		snapshot.Invocation = &tasks.Invocation{ForwardPort: port}
	}

	return snapshot, nil
}

func (self *recordingOwners) ForgetPort(id string, port uint16) bool {
	self.forgotten = append(self.forgotten, Route{Port: port, TaskName: id})

	return true
}

func recordingForwarder(forwarded *[]uint16) Forwarder {
	return Forwarder{
		Forward: func(port uint16) error {
			*forwarded = append(*forwarded, port)
			return nil
		},
		Revoke: func(port uint16) error {
			*forwarded = slices.DeleteFunc(*forwarded, func(open uint16) bool { return open == port })
			return nil
		},
	}
}

func TestForwardingAPortOpensItAndRecordsTheWholeSet(t *testing.T) {
	var forwarded []uint16
	ports := NewForwards(recordingForwarder(&forwarded), testHost)

	if _, err := ports.Forward(8080); err != nil {
		t.Fatal(err)
	}
	event, err := ports.Forward(3000)
	if err != nil {
		t.Fatal(err)
	}

	if !slices.Equal(forwarded, []uint16{8080, 3000}) {
		t.Errorf("got opened ports %v, want [8080 3000]", forwarded)
	}
	if !slices.Equal(ports.GetCurrent(), []uint16{3000, 8080}) {
		t.Errorf("got current ports %v, want [3000 8080]", ports.GetCurrent())
	}
	if event.Name != "3000" {
		t.Errorf("got event name %q, want the port that changed", event.Name)
	}

	recorded, found := FindLastRecordedForwards([]agent.Event{event})
	if !found || !slices.Equal(recorded, []Route{{Port: 3000}, {Port: 8080}}) {
		t.Errorf("got recorded ports %v and %t, want the whole set", recorded, found)
	}
}

func TestRevokingAPortClosesItAndLeavesTheRestBehind(t *testing.T) {
	var forwarded []uint16
	ports := NewForwards(recordingForwarder(&forwarded), testHost)

	if _, err := ports.Forward(8080); err != nil {
		t.Fatal(err)
	}
	if _, err := ports.Forward(3000); err != nil {
		t.Fatal(err)
	}
	event, err := ports.Revoke(8080)
	if err != nil {
		t.Fatal(err)
	}

	if !slices.Equal(forwarded, []uint16{3000}) {
		t.Errorf("got opened ports %v, want [3000]", forwarded)
	}
	recorded, found := FindLastRecordedForwards([]agent.Event{event})
	if !found || !slices.Equal(recorded, []Route{{Port: 3000}}) {
		t.Errorf("got recorded ports %v and %t, want [3000]", recorded, found)
	}
	if _, err := ports.Revoke(8080); err == nil {
		t.Error("revoking a port that was not forwarded was allowed")
	}
}

func TestAPortIsRefusedWhenItCannotBeForwarded(t *testing.T) {
	var forwarded []uint16
	ports := NewForwards(recordingForwarder(&forwarded), testHost)

	for name, port := range map[string]uint16{
		"zero":     0,
		"reserved": 1023,
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := ports.Forward(port); err == nil {
				t.Errorf("port %d was forwarded", port)
			}
		})
	}

	if _, err := ports.Forward(8080); err != nil {
		t.Fatal(err)
	}
	if _, err := ports.Forward(8080); err == nil {
		t.Error("a port was forwarded twice")
	}
	if len(forwarded) != 1 {
		t.Errorf("got opened ports %v, want only the one that was allowed", forwarded)
	}
}

func TestForwardingIsRefusedWithoutASandboxToForwardFrom(t *testing.T) {
	ports := NewForwards(Forwarder{}, testHost)

	_, err := ports.Forward(8080)
	if err == nil || !strings.Contains(err.Error(), "sandbox") {
		t.Errorf("got %v, want a refusal naming the sandbox", err)
	}
}

func TestARestoredSessionOpensThePortsItRecordedAndReportsTheRest(t *testing.T) {
	refused := errors.New("address already in use")
	ports, result := NewRestoredForwards(Forwarder{
		Forward: func(port uint16) error {
			if port == 3000 {
				return refused
			}
			return nil
		},
		Revoke: func(uint16) error { return nil },
	}, testHost, []Route{{Port: 3000}, {Port: 8080, TaskName: "docs"}})

	if !slices.Equal(ports.GetCurrent(), []uint16{8080}) {
		t.Errorf("got current ports %v, want [8080]", ports.GetCurrent())
	}
	if routes := ports.GetRoutes(); !slices.Equal(routes, []Route{{Port: 8080, TaskName: "docs"}}) {
		t.Errorf("got routes %#v, want the restored task association", routes)
	}
	if len(result.Failures) != 1 || result.Failures[0].Port != 3000 {
		t.Fatalf("got failures %v, want the port that could not be opened", result.Failures)
	}
	if !errors.Is(result.Failures[0].Err, refused) {
		t.Errorf("got %v, want the reason the port was refused", result.Failures[0].Err)
	}
}

func TestARestoredSessionSaysNothingAboutThePortsItWasAlreadyToldOf(t *testing.T) {
	var forwarded []uint16
	ports, _ := NewRestoredForwards(recordingForwarder(&forwarded), testHost, []Route{{Port: 8080, TaskName: "docs"}})

	if told := ports.Peek(); told != "" {
		t.Errorf("got %q, want nothing said about a restored port", told)
	}
	if _, err := ports.Forward(3000); err != nil {
		t.Fatal(err)
	}
	if told := ports.Inject(); !strings.Contains(told, "3000") || strings.Contains(told, "8080") {
		t.Errorf("got %q, want only the newly forwarded port", told)
	}
}

func TestTheModelIsToldWhenAPortOpensAndWhenItCloses(t *testing.T) {
	var forwarded []uint16
	ports := NewForwards(recordingForwarder(&forwarded), testHost)

	if _, err := ports.Forward(8080); err != nil {
		t.Fatal(err)
	}
	told := ports.Inject()
	if !strings.Contains(told, "8080") || !strings.Contains(told, FormatURL(testHost, 8080)) {
		t.Errorf("got %q, want the port and the address it is reachable at", told)
	}

	if _, err := ports.Revoke(8080); err != nil {
		t.Fatal(err)
	}
	told = ports.Inject()
	if !strings.Contains(told, "no longer reachable") {
		t.Errorf("got %q, want the port to be said to have gone", told)
	}
}

func TestANoticeSaysWhetherThePortIsForwarded(t *testing.T) {
	opened, err := BuildForwardChangeEvent(testHost, 8080, []Route{{Port: 8080}})
	if err != nil {
		t.Fatal(err)
	}
	notice, isSaid := FormatForwardNotice(opened)
	if !isSaid || notice != "Port 8080 is now forwarded to "+FormatURL(testHost, 8080)+"." {
		t.Errorf("got %q and %t", notice, isSaid)
	}

	closed, err := BuildForwardChangeEvent(testHost, 8080, nil)
	if err != nil {
		t.Fatal(err)
	}
	notice, isSaid = FormatForwardNotice(closed)
	if !isSaid || notice != "Port 8080 is no longer forwarded." {
		t.Errorf("got %q and %t", notice, isSaid)
	}

	if _, isSaid := FormatForwardNotice(agent.Event{Kind: ForwardChange}); isSaid {
		t.Error("an event naming no port was rendered")
	}
	if _, isSaid := FormatForwardNotice(agent.Event{Kind: "other", Name: "8080"}); isSaid {
		t.Error("an event of another kind was rendered")
	}
}

func TestASummaryCountsTheForwardedPorts(t *testing.T) {
	for name, shape := range map[string]struct {
		ports []uint16
		want  string
	}{
		"none": {ports: nil, want: "none"},
		"one":  {ports: []uint16{8080}, want: "1 forwarded port"},
		"two":  {ports: []uint16{3000, 8080}, want: "2 forwarded ports"},
	} {
		t.Run(name, func(t *testing.T) {
			event, err := BuildForwardChangeEvent(testHost, 8080, routesForPorts(shape.ports...))
			if err != nil {
				t.Fatal(err)
			}
			summary, isSaid := ForwardSummary(event)
			if !isSaid || summary != shape.want {
				t.Errorf("got %q and %t, want %q", summary, isSaid, shape.want)
			}
		})
	}
}

func TestAnOlderPortEventRestoresWithoutATaskAssociation(t *testing.T) {
	event := agent.Event{
		Kind:  ForwardChange,
		State: []byte(`{"host":"127.9.9.9","ports":[8080]}`),
	}

	routes, found := FindLastRecordedForwards([]agent.Event{event})
	if !found || !slices.Equal(routes, []Route{{Port: 8080}}) {
		t.Errorf("got routes %#v and %t, want the unassociated port", routes, found)
	}
}

func TestInvalidStateIsNotReadBackAsAnEmptyGrant(t *testing.T) {
	if _, found := FindLastRecordedForwards([]agent.Event{{Kind: ForwardChange, State: []byte(`{"ports":[0]}`)}}); found {
		t.Error("state naming port 0 was restored")
	}
	if _, found := FindLastRecordedForwards([]agent.Event{{Kind: ForwardChange, State: []byte(`not json`)}}); found {
		t.Error("malformed state was restored")
	}
}

func TestAPortIsParsedOnlyWhenItIsOne(t *testing.T) {
	port, err := ParsePort(" 8080 ")
	if err != nil || port != 8080 {
		t.Errorf("got %d and %v", port, err)
	}
	for _, written := range []string{"", "0", "-1", "65536", "http", "80 80"} {
		if _, err := ParsePort(written); err == nil {
			t.Errorf("%q was read as a port", written)
		}
	}
}

func TestAnAddressIsDerivedFromTheSessionNameAndIsAlwaysLoopback(t *testing.T) {
	for _, sessionName := range []string{"tame-impala", "ornate-grouse", "ready-tiger", "zany-bat", "", "a"} {
		address, err := netip.ParseAddr(DeriveAddress(sessionName))
		if err != nil {
			t.Fatalf("%q gave %v", sessionName, err)
		}
		if !address.IsLoopback() {
			t.Errorf("%q gave %s, want a loopback address", sessionName, address)
		}
		if last := address.As4()[3]; last == 0 || last == 255 {
			t.Errorf("%q gave %s, want a usable host octet", sessionName, address)
		}
		if address.String() == LocalHost {
			t.Errorf("%q gave the standard loopback address, want one of its own", sessionName)
		}
		if again := DeriveAddress(sessionName); again != address.String() {
			t.Errorf("%q gave %s and then %s, want the same address on resume", sessionName, address, again)
		}
	}

	if DeriveAddress("tame-impala") == DeriveAddress("ornate-grouse") {
		t.Error("two sessions were given the same address")
	}
}

func TestWhatTheModelForwardsIsAnnouncedToTheUmwelt(t *testing.T) {
	var forwarded []uint16
	ports := NewForwards(recordingForwarder(&forwarded), testHost)
	access := ports.ForModel()

	address, err := access.Forward(8080, "docs")
	if err != nil {
		t.Fatal(err)
	}
	if address != FormatURL(testHost, 8080) {
		t.Errorf("got %q, want the address the user can open", address)
	}
	if publications := access.List(); len(publications) != 1 || publications[0].Port != 8080 || publications[0].TaskName != "docs" {
		t.Errorf("got %#v, want the forwarded port", publications)
	}

	event := <-ports.GetChanges()
	if event.Kind != ForwardChange || event.Name != "8080" {
		t.Errorf("got %#v, want the port that was forwarded", event)
	}
	recorded, found := FindLastRecordedForwards([]agent.Event{event})
	if !found || !slices.Equal(recorded, []Route{{Port: 8080, TaskName: "docs"}}) {
		t.Errorf("got recorded routes %#v and %t, want the task association", recorded, found)
	}

	if err := access.Revoke(8080); err != nil {
		t.Fatal(err)
	}
	if event := <-ports.GetChanges(); event.Kind != ForwardChange || event.Name != "8080" {
		t.Errorf("got %#v, want the port that was revoked", event)
	}
	if publications := access.List(); len(publications) != 0 {
		t.Errorf("got %#v, want nothing forwarded", publications)
	}
}

func TestWhatTheModelCannotForwardIsNotAnnounced(t *testing.T) {
	var forwarded []uint16
	ports := NewForwards(recordingForwarder(&forwarded), testHost)
	access := ports.ForModel()

	if _, err := access.Forward(80, ""); err == nil {
		t.Fatal("a reserved port was forwarded")
	}
	if err := access.Revoke(8080); err == nil {
		t.Fatal("a port that was not forwarded was closed")
	}

	select {
	case event := <-ports.GetChanges():
		t.Errorf("got %#v, want nothing announced", event)
	default:
	}
}

func TestTheModelForwardingAPortAlreadyForwardedForTheSameTaskChangesNothing(t *testing.T) {
	var forwarded []uint16
	ports := NewForwards(recordingForwarder(&forwarded), testHost)
	access := ports.ForModel()

	if _, err := access.Forward(8080, "docs"); err != nil {
		t.Fatal(err)
	}
	<-ports.GetChanges()

	address, err := access.Forward(8080, "docs")
	if err != nil {
		t.Fatalf("got %v, want the standing forward reused", err)
	}
	if address != FormatURL(testHost, 8080) {
		t.Errorf("got %q, want the address the user can open", address)
	}
	if !slices.Equal(forwarded, []uint16{8080}) {
		t.Errorf("got opened ports %v, want 8080 opened once", forwarded)
	}
	select {
	case event := <-ports.GetChanges():
		t.Errorf("got %#v, want nothing announced", event)
	default:
	}
}

func TestTheModelForwardingAPortAlreadyForwardedForAnotherTaskIsRefused(t *testing.T) {
	var forwarded []uint16
	ports := NewForwards(recordingForwarder(&forwarded), testHost)
	ports.SetOwners(&recordingOwners{states: map[string]tasks.State{"docs": tasks.Running}})
	access := ports.ForModel()

	if _, err := access.Forward(8080, "docs"); err != nil {
		t.Fatal(err)
	}
	if _, err := access.Forward(8080, "api"); err == nil {
		t.Fatal("a port forwarded for one task was taken by another")
	}
}

func TestTheModelStartingATaskOnAPortForwardedForNoTaskTakesTheForwardOver(t *testing.T) {
	var forwarded []uint16
	ports := NewForwards(recordingForwarder(&forwarded), testHost)
	access := ports.ForModel()

	if _, err := access.Forward(8080, ""); err != nil {
		t.Fatal(err)
	}
	<-ports.GetChanges()

	address, err := access.Forward(8080, "docs")
	if err != nil {
		t.Fatalf("got %v, want the unclaimed forward taken over", err)
	}
	if address != FormatURL(testHost, 8080) {
		t.Errorf("got %q, want the address the user can open", address)
	}
	if !slices.Equal(forwarded, []uint16{8080}) {
		t.Errorf("got opened ports %v, want 8080 opened once", forwarded)
	}

	event := <-ports.GetChanges()
	recorded, found := FindLastRecordedForwards([]agent.Event{event})
	if !found || !slices.Equal(recorded, []Route{{Port: 8080, TaskName: "docs"}}) {
		t.Errorf("got recorded routes %#v and %t, want the task association", recorded, found)
	}
	if notice, _ := FormatForwardNotice(event); notice != "Port 8080 now belongs to task docs." {
		t.Errorf("got notice %q, want the port handed to the task", notice)
	}
}

func TestAForwardIsHeldForATaskThatHasNotStarted(t *testing.T) {
	var forwarded []uint16
	ports := NewForwards(recordingForwarder(&forwarded), testHost)
	ports.SetOwners(&recordingOwners{})
	access := ports.ForModel()

	if _, err := access.Forward(8080, "docs"); err != nil {
		t.Fatal(err)
	}
	if _, err := access.Forward(8080, "api"); err == nil {
		t.Fatal("a port forwarded for a task yet to start was taken by another")
	}
}

func TestATaskTakesOverAForwardWhoseTaskHasEnded(t *testing.T) {
	var forwarded []uint16
	ports := NewForwards(recordingForwarder(&forwarded), testHost)
	owners := &recordingOwners{states: map[string]tasks.State{"docs": tasks.Stopped}}
	ports.SetOwners(owners)
	access := ports.ForModel()

	if _, err := access.Forward(8080, "docs"); err != nil {
		t.Fatal(err)
	}
	<-ports.GetChanges()

	if _, err := access.Forward(8080, "docs-1"); err != nil {
		t.Fatalf("got %v, want the ended task's forward taken over", err)
	}
	if !slices.Equal(forwarded, []uint16{8080}) {
		t.Errorf("got opened ports %v, want 8080 opened once", forwarded)
	}
	if !slices.Equal(owners.forgotten, []Route{{Port: 8080, TaskName: "docs"}}) {
		t.Errorf("got forgotten routes %+v, want the ended task to forget its port", owners.forgotten)
	}
	if notice, _ := FormatForwardNotice(<-ports.GetChanges()); notice != "Port 8080 now belongs to task docs-1." {
		t.Errorf("got notice %q, want the port handed to the new task", notice)
	}
}

func TestATaskTakesOverAForwardWhoseNamedTaskNoLongerForwardsIt(t *testing.T) {
	var forwarded []uint16
	ports := NewForwards(recordingForwarder(&forwarded), testHost)
	owners := &recordingOwners{states: map[string]tasks.State{"docs": tasks.Running}, ports: map[string]uint16{"docs": 8080}}
	ports.SetOwners(owners)
	access := ports.ForModel()

	if _, err := access.Forward(8080, "docs"); err != nil {
		t.Fatal(err)
	}
	if _, err := access.Forward(8080, "api"); err == nil {
		t.Fatal("a port that its running task forwards was taken by another")
	}
	owners.ports["docs"] = 0
	if _, err := access.Forward(8080, "api"); err != nil {
		t.Fatalf("got %v, want the forward taken from a task that no longer asks for it", err)
	}
}

func TestAForwardHeldByATaskIsNotGivenUpToNoTask(t *testing.T) {
	var forwarded []uint16
	ports := NewForwards(recordingForwarder(&forwarded), testHost)
	access := ports.ForModel()

	if _, err := access.Forward(8080, "docs"); err != nil {
		t.Fatal(err)
	}
	if _, err := access.Forward(8080, ""); err == nil {
		t.Fatal("a port forwarded for a task was taken back from it")
	}
}

func routesForPorts(ports ...uint16) []Route {
	routes := make([]Route, 0, len(ports))
	for _, port := range ports {
		routes = append(routes, Route{Port: port})
	}

	return routes
}

func TestAPortAtTheLowestBindableNumberIsForwarded(t *testing.T) {
	var forwarded []uint16
	ports := NewForwards(recordingForwarder(&forwarded), testHost)

	if _, err := ports.Forward(lowestPort - 1); err == nil {
		t.Errorf("port %d was forwarded", lowestPort-1)
	}
	if _, err := ports.Forward(lowestPort); err != nil {
		t.Errorf("port %d was refused: %v", lowestPort, err)
	}
	if _, err := ports.Forward(65535); err != nil {
		t.Errorf("port 65535 was refused: %v", err)
	}
}

func TestAPortTheKeeperCannotOpenIsNeitherRecordedNorTold(t *testing.T) {
	refused := errors.New("address already in use")
	ports := NewForwards(Forwarder{
		Forward: func(uint16) error { return refused },
		Revoke:  func(uint16) error { return nil },
	}, testHost)

	if _, err := ports.Forward(8080); !errors.Is(err, refused) {
		t.Errorf("got %v, want the keeper's own refusal", err)
	}
	if len(ports.GetCurrent()) != 0 {
		t.Errorf("got current ports %v, want none", ports.GetCurrent())
	}
	if told := ports.Inject(); told != "" {
		t.Errorf("the model was told of a port that never opened: %q", told)
	}
	if len(ports.changes) != 0 {
		t.Errorf("a port that never opened was announced")
	}
}

func TestAPortTheKeeperCannotCloseStaysForwarded(t *testing.T) {
	refused := errors.New("the keeper went away")
	var isRefusing bool
	ports := NewForwards(Forwarder{
		Forward: func(uint16) error { return nil },
		Revoke: func(uint16) error {
			if isRefusing {
				return refused
			}
			return nil
		},
	}, testHost)
	if _, err := ports.Forward(8080); err != nil {
		t.Fatal(err)
	}
	ports.Inject()

	isRefusing = true
	if _, err := ports.Revoke(8080); !errors.Is(err, refused) {
		t.Errorf("got %v, want the keeper's own refusal", err)
	}
	if !slices.Equal(ports.GetCurrent(), []uint16{8080}) {
		t.Errorf("got current ports %v, want the port left forwarded", ports.GetCurrent())
	}
	if told := ports.Inject(); told != "" {
		t.Errorf("the model was told of a change that did not happen: %q", told)
	}
}

func TestOnlyASetNumberOfPortsMayBeForwardedAtOnce(t *testing.T) {
	var forwarded []uint16
	ports := NewForwards(recordingForwarder(&forwarded), testHost)

	for offset := range maxForwardedPorts {
		if _, err := ports.Forward(uint16(8000 + offset)); err != nil {
			t.Fatalf("port %d was refused below the limit: %v", 8000+offset, err)
		}
	}
	if _, err := ports.Forward(9000); err == nil || !strings.Contains(err.Error(), "as many as a session may open") {
		t.Errorf("got %v, want the limit named", err)
	}

	if _, err := ports.Revoke(8000); err != nil {
		t.Fatal(err)
	}
	if _, err := ports.Forward(9000); err != nil {
		t.Errorf("a port was refused after room was made: %v", err)
	}
}

func TestARevokedPortCanBeForwardedAgain(t *testing.T) {
	var forwarded []uint16
	ports := NewForwards(recordingForwarder(&forwarded), testHost)

	for range 2 {
		if _, err := ports.Forward(8080); err != nil {
			t.Fatal(err)
		}
		if _, err := ports.Revoke(8080); err != nil {
			t.Fatal(err)
		}
	}
	if len(forwarded) != 0 {
		t.Errorf("got open ports %v, want none", forwarded)
	}
}

func TestOnlyAForwardChangeIsRestoredFromTheJournal(t *testing.T) {
	forwarded, err := BuildForwardChangeEvent(testHost, 8080, []Route{{Port: 8080}})
	if err != nil {
		t.Fatal(err)
	}
	other := agent.Event{Kind: "sandbox_to_host_change", Name: "3000", State: []byte(`{"ports":[3000]}`)}

	recorded, found := FindLastRecordedForwards([]agent.Event{forwarded, other})
	if !found || !slices.Equal(recorded, []Route{{Port: 8080}}) {
		t.Errorf("got %v and %t, want the forward alone", recorded, found)
	}
	if _, found := FindLastRecordedForwards([]agent.Event{other}); found {
		t.Error("an event of another kind was read as a forward")
	}
	if _, isSaid := FormatForwardNotice(other); isSaid {
		t.Error("an event of another kind was rendered as a forward")
	}
}

func TestATaskOwnsItsPublishedPortAcrossRestoration(t *testing.T) {
	var opened []uint16
	ports := NewForwards(recordingForwarder(&opened), testHost)
	access := ports.ForModel()
	address, err := access.Forward(8000, "docs")
	if err != nil || address != "http://127.0.0.1:8000" {
		t.Fatalf("task publication returned %q, %v", address, err)
	}
	event := <-ports.GetChanges()
	routes, isRecorded := FindLastRecordedForwards([]agent.Event{event})
	if !isRecorded || !slices.Equal(routes, []Route{{Port: 8000, TaskName: "docs"}}) {
		t.Fatalf("task ownership was not recorded: %+v", routes)
	}
	if _, err := access.Forward(8000, "docs"); err != nil || len(opened) != 1 {
		t.Errorf("the same task could not retain its port: %v, %v", err, opened)
	}
	if _, err := access.Forward(8000, "api"); err == nil {
		t.Error("another task stole the published port")
	}
	var reopened []uint16
	restored, _ := NewRestoredForwards(recordingForwarder(&reopened), testHost, routes)
	if !slices.Equal(restored.GetRoutes(), routes) || !slices.Equal(reopened, []uint16{8000}) {
		t.Errorf("restoration lost task ownership: %+v, %v", restored.GetRoutes(), reopened)
	}
}

func TestATaskCanAdoptAnUnownedForward(t *testing.T) {
	var opened []uint16
	ports := NewForwards(recordingForwarder(&opened), testHost)
	if _, err := ports.Forward(8000); err != nil {
		t.Fatal(err)
	}
	if _, err := ports.ForModel().Forward(8000, "docs"); err != nil {
		t.Fatal(err)
	}
	event := <-ports.GetChanges()
	if notice, isDrawn := FormatForwardNotice(event); !isDrawn || !strings.Contains(notice, "belongs to task docs") {
		t.Errorf("task adoption was not described: %q, %t", notice, isDrawn)
	}
	if len(opened) != 1 {
		t.Errorf("adoption opened another forward: %v", opened)
	}
}

func TestRevokingAPortNamesTheTaskThatOwnedIt(t *testing.T) {
	var opened []uint16
	ports := NewForwards(recordingForwarder(&opened), testHost)
	owners := &recordingOwners{}
	ports.SetOwners(owners)
	if _, err := ports.ForModel().Forward(8000, "docs"); err != nil {
		t.Fatal(err)
	}
	if _, err := ports.Revoke(8000); err != nil {
		t.Fatal(err)
	}
	if _, err := ports.Revoke(8000); err == nil {
		t.Error("a port was revoked twice")
	}
	if !slices.Equal(owners.forgotten, []Route{{Port: 8000, TaskName: "docs"}}) {
		t.Errorf("revocation reported %+v", owners.forgotten)
	}
}
