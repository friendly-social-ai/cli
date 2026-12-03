package community

import (
	"testing"

	sdk "git.getfriend.ly/ai/golang-sdk"
)

func TestFirstLineShowsLeadingDisplayMath(t *testing.T) {
	tests := []struct {
		name, text, want string
	}{
		{"dollars", "$$\n\\alpha^2\n$$\nmore", "α²"},
		{"math code block", "```math\n\\alpha^2\n```", "α²"},
		{"unsupported shows tex", "$$\na \\\\\nb\n$$", `a \\ b`},
		{"text before math", "see\n$$\n\\alpha\n$$", "see"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := FirstLine(sdk.CommunityPost{Rich: &sdk.RichDetails{Markdown: tt.text}}); got != tt.want {
				t.Errorf("FirstLine(%q) = %q, want %q", tt.text, got, tt.want)
			}
		})
	}
}
