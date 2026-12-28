package claude

import "testing"

func TestWorkStatusSpinnerLine(t *testing.T) {
	cases := []struct {
		name     string
		screen   string
		duration string
		tokens   string
	}{
		{
			"时长与 tokens",
			"● Unfurling… (3m 3s · ↓ 12.6k tokens · deep in thought)\n",
			"3m 3s", "↓ 12.6k tokens",
		},
		{
			"小时级",
			"● Working… (1h 2m 3s · ↓ 45.2k tokens)\n",
			"1h 2m 3s", "↓ 45.2k tokens",
		},
		{
			"只有秒数",
			"● Thinking… (45s)\n",
			"45s", "",
		},
		{
			"只有 tokens",
			"● Unfurling… (↓ 8k tokens)\n",
			"", "↓ 8k tokens",
		},
	}
	for _, c := range cases {
		st := WorkStatus(c.screen)
		if st == nil {
			t.Fatalf("%s: WorkStatus = nil, want {%q %q}", c.name, c.duration, c.tokens)
		}
		if st.Duration != c.duration || st.Tokens != c.tokens {
			t.Errorf("%s: WorkStatus = {%q %q}, want {%q %q}", c.name, st.Duration, st.Tokens, c.duration, c.tokens)
		}
	}
	for _, screen := range []string{
		"● Baking\n",
		"no spinner here\n❯\n",
		"  ⏵⏵ bypass permissions on (shift+tab to cycle)\n",
	} {
		if st := WorkStatus(screen); st != nil {
			t.Errorf("WorkStatus(%q) = %+v, want nil", screen, st)
		}
	}
}
