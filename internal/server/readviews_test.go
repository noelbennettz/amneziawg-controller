package server

import (
	"testing"

	"amneziawg-controller/internal/contract"
)

// The named reads exist for pages, and this is the list of pages that show one.
// A read nobody asks for is a route nobody tests; a read naming a route that is
// not in the installation's allow list is a button that would always fail. This
// test is what keeps the three tables from drifting apart.
func TestEveryNamedReadIsAskedForByAPage(t *testing.T) {
	used := map[string]string{}
	for _, name := range installationReadsUsed {
		used[name] = "the installation's Advanced page"
	}
	for _, name := range serverReadsUsed {
		used[name] = "the server's Advanced page"
	}
	for _, name := range clientReadsUsed {
		used[name] = "a client row"
	}

	for _, view := range readViews {
		if _, ok := used[view.Name]; !ok {
			t.Errorf("read %q is defined but no page asks for it", view.Name)
		}
		if _, ok := contract.OpByName(view.Op); !ok {
			t.Errorf("read %q names operation %q, which is not in the allow list", view.Name, view.Op)
		}
	}
	for name, page := range used {
		if _, ok := readViewByName(name); !ok {
			t.Errorf("%s asks for read %q, which is not defined", page, name)
		}
	}
}
