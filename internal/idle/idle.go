package idle

import (
	"sync"
	"time"
)

type Activity struct {
	mutex    sync.Mutex
	now      func() time.Time
	lastSeen time.Time
}

func NewActivity(now func() time.Time) *Activity {
	return &Activity{now: now, lastSeen: now()}
}

func (self *Activity) Observe() {
	self.mutex.Lock()
	defer self.mutex.Unlock()

	self.lastSeen = self.now()
}

func (self *Activity) GetIdleTime() (time.Duration, bool) {
	self.mutex.Lock()
	defer self.mutex.Unlock()

	return max(self.now().Sub(self.lastSeen), 0), true
}
