package cmd

import "testing"

// The 3-step setup flow was cut down to agent registration only; the
// hidden flags for the removed steps must not linger as silent no-ops.
func TestSetupDeadFlagsAreGone(t *testing.T) {
	for _, name := range []string{"skip-providers", "skip-warm"} {
		if setupCmd.Flags().Lookup(name) != nil {
			t.Errorf("dead flag --%s is still registered", name)
		}
	}
	for _, name := range []string{"print-only", "skip-agents"} {
		if setupCmd.Flags().Lookup(name) == nil {
			t.Errorf("live flag --%s is missing", name)
		}
	}
}
