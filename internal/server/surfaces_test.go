package server

import (
	"testing"

	"amneziawg-controller/internal/contract"
)

// TestEveryContractOperationHasADeclaredSurface is the anti-drift check for
// the one operation catalogue: every route in the contract's allow list has a
// surface, a reason if it is not offered, and the permission the centralized
// API enforces. A read cannot name an operation declared absent.
func TestEveryContractOperationHasADeclaredSurface(t *testing.T) {
	readOps := map[string]bool{}
	for _, view := range readViews {
		spec, ok := operationSpecOf(view.Op)
		if !ok {
			t.Errorf("read %q names operation %q with no declared spec", view.Name, view.Op)
			continue
		}
		if spec.Kind != surfaceRead {
			t.Errorf("read %q names operation %q declared %q, want %q", view.Name, view.Op, spec.Kind, surfaceRead)
		}
		readOps[view.Op] = true
	}
	for _, op := range contract.Ops {
		spec, ok := operationSpecOf(op.Name)
		if !ok {
			t.Errorf("contract operation %q has no declared spec", op.Name)
			continue
		}
		switch spec.Kind {
		case surfaceForm:
			if readOps[op.Name] {
				t.Errorf("operation %q is both a form and a read", op.Name)
			}
		case surfaceRead:
			if !readOps[op.Name] {
				t.Errorf("operation %q is declared a read, but no readView names it", op.Name)
			}
		case surfaceNotOffered:
			if spec.Reason == "" {
				t.Errorf("operation %q is marked not offered with no reason", op.Name)
			}
		default:
			t.Errorf("operation %q has unknown surface kind %q", op.Name, spec.Kind)
		}
		if spec.Permission == "" {
			t.Errorf("operation %q has no permission for the API", op.Name)
		}
		if spec.Kind == surfaceNotOffered && spec.Reason == "" {
			t.Errorf("not-offered operation %q has no reason", op.Name)
		}
	}
	for name := range operationSpecs {
		if _, ok := contract.OpByName(name); !ok {
			t.Errorf("declared operation %q is not an operation in the contract", name)
		}
	}
}
