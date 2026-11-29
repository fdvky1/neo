package bot

import "testing"

// Lifecycle guards must hold with no client at all, so a mistake there cannot
// panic the process before WhatsApp is ever configured.
func TestStoppedByDefault(t *testing.T) {
	b := New(nil, nil)
	if got := b.State().Phase; got != PhaseStopped {
		t.Fatalf("phase = %q, want %q", got, PhaseStopped)
	}

	// Stopping or shutting down an idle bot is a no-op, not a panic.
	b.Stop()
	b.Shutdown()

	if st := b.State(); st.Running || st.LoggedIn || st.QR != "" {
		t.Fatalf("idle state = %+v, want all false and no QR", st)
	}
}

func TestResumeHonoursStoppedIntent(t *testing.T) {
	// Resume(false) must not touch the container; a nil one would panic if it did.
	if err := New(nil, nil).Resume(false); err != nil {
		t.Fatalf("Resume(false) = %v, want nil", err)
	}
}
