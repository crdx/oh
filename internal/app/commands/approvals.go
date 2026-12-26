package commands

import (
	"fmt"

	"crdx.org/oh/internal/app/approval"
	"crdx.org/oh/internal/app/revocation"
	"crdx.org/oh/internal/app/tr"
)

type ApprovalRevocations struct {
	Broker *approval.Broker
}

func (self ApprovalRevocations) ListTargets() []revocation.Target {
	var targets []revocation.Target
	for _, memory := range self.Broker.ListRemembered() {
		targets = append(targets, revocation.Target{Key: memory.Key, Description: tr.ApprovalTarget})
	}
	return targets
}

func (self ApprovalRevocations) Revoke(key string) (revocation.Result, error) {
	if !self.Broker.Forget(key) {
		return revocation.Result{}, fmt.Errorf(tr.NoApproval, key)
	}
	return revocation.Result{Message: fmt.Sprintf(tr.ApprovalRevoked, key)}, nil
}
