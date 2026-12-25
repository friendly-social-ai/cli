package community

import (
	"testing"
	"time"

	sdk "git.getfriend.ly/ai/golang-sdk"
	"github.com/charmbracelet/x/ansi"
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

func TestFirstLineDropsEmphasis(t *testing.T) {
	tests := map[string]string{
		"read *The Dispossessed* now": "read The Dispossessed now",
		"_so_ good":                   "so good",
		"2 * 3 * 4":                   "2 * 3 * 4",
		"a*b*c and snake_case_name":   "a*b*c and snake_case_name",
	}

	for text, want := range tests {
		if got := FirstLine(sdk.CommunityPost{Rich: &sdk.RichDetails{Markdown: text}}); got != want {
			t.Errorf("FirstLine(%q) = %q, want %q", text, got, want)
		}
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

func TestPreviewShowsSharedPosts(t *testing.T) {
	user := func(id int64, name string) sdk.UserDetails {
		nickname, err := sdk.NewNickname(name)
		if err != nil {
			t.Fatal(err)
		}

		return sdk.UserDetails{Id: sdk.NewUserId(id), Nickname: nickname}
	}

	alice, bob, carol := user(1, "alice"), user(2, "bob"), user(3, "carol")
	post := sdk.CommunityPost{
		Type:     "plain",
		Instant:  time.Now(),
		Rich:     &sdk.RichDetails{Markdown: "hello"},
		Owner:    &bob,
		SharedBy: []sdk.UserDetails{alice, carol},
	}

	tests := []struct {
		name  string
		owner sdk.UserId
		want  string
	}{
		{"shared by the listed user", alice.Id, "bob · just now · via alice +1\nhello"},
		{"posted by the listed user", bob.Id, "just now · via alice +1\nhello"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := ansi.Strip(Preview(post, tt.owner, 80)); got != tt.want {
				t.Errorf("Preview() = %q, want %q", got, tt.want)
			}
		})
	}
}
