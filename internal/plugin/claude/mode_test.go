package claude

import "testing"

func TestModeLineFormats(t *testing.T) {
	cases := []struct {
		line string
		want string
	}{
		{"  ⏵⏵ bypass permissions on (shift+tab to cycle)", "bypass permissions"},
		{"  ⏵⏵ bypass permissions on · 1 shell · ↓ to manage", "bypass permissions"},
		{"  ⏸ plan mode on (shift+tab to cycle)", "plan mode"},
		{"  ⏸ manual mode on (shift+tab to cycle)", "manual mode"},
		{"  ⏸ manual mode on · 2 shells · ↓ to manage", "manual mode"},
		{"  ⏵⏵ accept edits on (shift+tab to cycle)", "accept edits"},
	}
	for _, c := range cases {
		if got := Mode("prefix\n" + c.line + "\n"); got != c.want {
			t.Errorf("Mode(%q) = %q, want %q", c.line, got, c.want)
		}
	}
	if got := Mode("no status line here\n❯\n"); got != "" {
		t.Errorf("unexpected mode: %q", got)
	}
}
