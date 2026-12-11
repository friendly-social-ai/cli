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

func TestFirstLineShowsMentions(t *testing.T) {
	nickname, err := sdk.NewNickname("bob")
	if err != nil {
		t.Fatal(err)
	}

	bob := sdk.UserDetails{Nickname: nickname}
	post := sdk.CommunityPost{Rich: &sdk.RichDetails{
		Markdown: "hi ![](friendly://entity?id=0) and ![](friendly://entity?id=1)!",
		Entities: map[sdk.RichEntityId]sdk.RichEntityDetails{sdk.NewRichEntityId(0): {Type: "mention", User: &bob}},
	}}

	if got, want := FirstLine(post), "hi @bob and !"; got != want {
		t.Errorf("FirstLine() = %q, want %q", got, want)
	}
}

func TestFirstLineCutsLongMentions(t *testing.T) {
	nickname, err := sdk.NewNickname("abcdefghijklmnopqrstuvwxyz")
	if err != nil {
		t.Fatal(err)
	}

	user := sdk.UserDetails{Nickname: nickname}
	post := sdk.CommunityPost{Rich: &sdk.RichDetails{
		Markdown: "hi ![](friendly://entity?id=0)",
		Entities: map[sdk.RichEntityId]sdk.RichEntityDetails{sdk.NewRichEntityId(0): {Type: "mention", User: &user}},
	}}

	if got, want := FirstLine(post), "hi @abcdefghijklmnopqrst…"; got != want {
		t.Errorf("FirstLine() = %q, want %q", got, want)
	}
}

func TestFirstLineShowsMediaTags(t *testing.T) {
	tests := []struct {
		name, text, want string
	}{
		{"video", `look <video src="https://example.com/a.mp4"></video>`, "look [video]"},
		{"audio", `<audio controls src='https://example.com/a.mp3'/> listen`, "[audio] listen"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := FirstLine(sdk.CommunityPost{Rich: &sdk.RichDetails{Markdown: tt.text}}); got != tt.want {
				t.Errorf("FirstLine(%q) = %q, want %q", tt.text, got, tt.want)
			}
		})
	}
}
