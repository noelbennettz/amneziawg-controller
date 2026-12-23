package server

import (
	"testing"

	"amneziawg-controller/internal/contract"
)

// TestEveryContractOperationHasADeclaredSurface is the anti-drift check for
// the form/read surface: every route in the contract's allow list is either a
// form, a named read, or explicitly marked as not offered with a reason. A new
// route or a new read cannot appear without a decision, and a read cannot name
// an operation declared absent.
func TestEveryContractOperationHasADeclaredSurface(t *testing.T) {
	readOps := map[string]bool{}
	for _, view := range readViews {
		surface, ok := operationSurfaces[view.Op]
		if !ok {
			t.Errorf("read %q names operation %q with no declared surface", view.Name, view.Op)
			continue
		}
		if surface.Kind != surfaceRead {
			t.Errorf("read %q names operation %q declared %q, want %q", view.Name, view.Op, surface.Kind, surfaceRead)
		}
		readOps[view.Op] = true
	}
	for _, op := range contract.Ops {
		surface, ok := operationSurfaces[op.Name]
		if !ok {
			t.Errorf("contract operation %q has no declared surface", op.Name)
			continue
		}
		switch surface.Kind {
		case surfaceForm:
			if readOps[op.Name] {
				t.Errorf("operation %q is both a form and a read", op.Name)
			}
		case surfaceRead:
			if !readOps[op.Name] {
				t.Errorf("operation %q is declared a read, but no readView names it", op.Name)
			}
		case surfaceNotOffered:
			if surface.Reason == "" {
				t.Errorf("operation %q is marked not offered with no reason", op.Name)
			}
		default:
			t.Errorf("operation %q has unknown surface kind %q", op.Name, surface.Kind)
		}
	}
	for name := range operationSurfaces {
		if _, ok := contract.OpByName(name); !ok {
			t.Errorf("declared surface %q is not an operation in the contract", name)
		}
	}
}
