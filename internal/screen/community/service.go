package community

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"time"

	"git.getfriend.ly/ai/cli/internal/imagefile"
	"git.getfriend.ly/ai/cli/internal/ui"
	sdk "git.getfriend.ly/ai/golang-sdk"
)

const (
	// maxImageBytes limits size of downloaded post images.
	maxImageBytes = 20 << 20
)

// Service provides logic of reading and writing community posts.
type Service struct {
	client *sdk.Client
	http   *http.Client
}

// NewService creates new Service from client.
func NewService(client *sdk.Client) *Service {
	return &Service{
		client: client,
		http:   &http.Client{Timeout: 30 * time.Second},
	}
}

func (s *Service) list(user *sdk.Authorization, cursor *sdk.CursorId) (*sdk.Cursor[sdk.CommunityPost], error) {
	return s.client.ListCommunity(context.Background(), user, cursor)
}

func (s *Service) details(user *sdk.Authorization, post sdk.CommunityPostDescriptor) (*sdk.CommunityPostDetails, error) {
	return s.client.GetCommunityPost(context.Background(), user, post)
}

func (s *Service) read(user *sdk.Authorization, post sdk.CommunityPostDescriptor) error {
	return s.client.ReadCommunityPost(context.Background(), user, post)
}

func (s *Service) replies(user *sdk.Authorization, post sdk.CommunityPostDescriptor, cursor *sdk.CursorId) (*sdk.Cursor[sdk.CommunityPostReply], error) {
	return s.client.GetCommunityReplies(context.Background(), user, post, cursor)
}

// post creates a post, or a reply when replyTo is not nil. continueThread sends the reply to the end of the thread.
func (s *Service) post(user *sdk.Authorization, draft sdk.RichDetails, replyTo *sdk.CommunityPostDescriptor, continueThread bool) (*sdk.CommunityPost, error) {
	rich, err := payload(draft)
	if err != nil {
		return nil, err
	}

	if continueThread {
		return s.client.ContinueCommunityThread(context.Background(), user, rich, *replyTo)
	}

	return s.client.PostCommunity(context.Background(), user, rich, replyTo)
}

// postPrivate creates a post visible only to user and the users it mentions.
func (s *Service) postPrivate(user *sdk.Authorization, draft sdk.RichDetails) (*sdk.CommunityPost, error) {
	rich, err := payload(draft)
	if err != nil {
		return nil, err
	}

	return s.client.PostPrivateCommunity(context.Background(), user, rich)
}

func (s *Service) edit(user *sdk.Authorization, id sdk.CommunityPostId, draft sdk.RichDetails) error {
	rich, err := payload(draft)
	if err != nil {
		return err
	}

	_, err = s.client.EditCommunityPost(context.Background(), user, id, rich)
	return err
}

// payload turns draft into rich text to send, mentioning users by id.
func payload(draft sdk.RichDetails) (sdk.CommunityPostRich, error) {
	entities := make(map[sdk.RichEntityId]sdk.RichEntityPayload, len(draft.Entities))
	for id, entity := range draft.Entities {
		entities[id] = sdk.NewRichMention(entity.User.Id)
	}

	return sdk.NewCommunityPostRich(draft.Markdown, entities)
}

// friends returns friends of the user, the ones a post can mention.
func (s *Service) friends(user *sdk.Authorization) ([]sdk.UserDetails, error) {
	network, err := s.client.GetNetworkDetails(context.Background(), user)
	if err != nil {
		return nil, err
	}

	return network.Friends, nil
}

// share shares post with the friends of user, or unshares it when shared is false.
func (s *Service) share(user *sdk.Authorization, post sdk.CommunityPostDescriptor, shared bool) error {
	if shared {
		return s.client.ShareCommunityPost(context.Background(), user, post)
	}

	return s.client.UnshareCommunityPost(context.Background(), user, post)
}

func (s *Service) delete(user *sdk.Authorization, id sdk.CommunityPostId) error {
	return s.client.DeleteCommunityPost(context.Background(), user, id)
}

// download fetches image at url, up to maxImageBytes.
func (s *Service) download(ctx context.Context, url string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, fmt.Errorf("failed to download image: %w", err)
	}

	resp, err := s.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("failed to download image: %w", err)
	}
	defer resp.Body.Close() //nolint:errcheck

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("failed to download image: status %d", resp.StatusCode)
	}

	data, err := io.ReadAll(io.LimitReader(resp.Body, maxImageBytes))
	if err != nil {
		return nil, fmt.Errorf("failed to download image: %w", err)
	}

	return data, nil
}

func (s *Service) image(ctx context.Context, url string) (image.Image, error) {
	data, err := s.download(ctx, url)
	if err != nil {
		return nil, err
	}

	return ui.DecodeImage(data)
}

// transfer counts the bytes of an upload while it runs. size is 0 until the upload starts.
type transfer struct{ sent, size atomic.Int64 }

// counted counts the bytes read through it as sent.
type counted struct {
	io.Reader
	transfer *transfer
}

func (c counted) Read(p []byte) (int, error) {
	n, err := c.Reader.Read(p)
	c.transfer.sent.Add(int64(n))
	return n, err
}

// upload sends image at path typed or dropped onto the terminal and returns its URL for embedding into a post. It
// counts the sent bytes in progress.
func (s *Service) upload(user *sdk.Authorization, path string, progress *transfer) (string, error) {
	path, err := imagefile.Clean(path)
	if err != nil {
		return "", err
	}

	f, err := os.Open(path)
	if err != nil {
		return "", fmt.Errorf("failed to open image: %w", err)
	}
	defer f.Close() //nolint:errcheck

	size, _, err := imagefile.Inspect(f, imagefile.MaxBytes)
	if err != nil {
		return "", err
	}

	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return "", fmt.Errorf("failed to read image: %w", err)
	}

	progress.size.Store(size)
	file, err := s.client.UploadFile(context.Background(), user, filepath.Base(path), counted{f, progress}, size)
	if err != nil {
		return "", err
	}

	return s.client.GetFileURL(file)
}

// uploadClipboard sends the image in the system clipboard and returns its URL for embedding into a post.
func (s *Service) uploadClipboard(user *sdk.Authorization, progress *transfer) (string, error) {
	path, err := clipboardImage()
	if err != nil {
		return "", err
	}
	defer os.Remove(path) //nolint:errcheck

	return s.upload(user, path, progress)
}

// readClipboard is the PowerShell script that prints the image in the clipboard as a png in base64.
const readClipboard = `Add-Type -AssemblyName System.Windows.Forms, System.Drawing
$image = [System.Windows.Forms.Clipboard]::GetImage()
if (!$image) { exit 1 }
$png = New-Object System.IO.MemoryStream
$image.Save($png, [System.Drawing.Imaging.ImageFormat]::Png)
[Convert]::ToBase64String($png.ToArray())`

// clipboardImage saves the image in the system clipboard to a temporary png file and returns its path. It reads the
// clipboard with osascript on macOS, PowerShell on Windows, and wl-paste or xclip elsewhere.
func clipboardImage() (string, error) {
	var cmd *exec.Cmd
	switch {
	case runtime.GOOS == "darwin":
		cmd = exec.Command("osascript", "-e", "the clipboard as «class PNGf»")
	case runtime.GOOS == "windows":
		cmd = exec.Command("powershell", "-NoProfile", "-STA", "-Command", readClipboard)
	case os.Getenv("WAYLAND_DISPLAY") != "":
		cmd = exec.Command("wl-paste", "--type", "image/png")
	default:
		cmd = exec.Command("xclip", "-selection", "clipboard", "-target", "image/png", "-out")
	}

	data, err := cmd.Output()
	var exit *exec.ExitError
	switch {
	case errors.As(err, &exit):
		return "", fmt.Errorf("no image in the clipboard")
	case err != nil:
		return "", fmt.Errorf("failed to read the clipboard: %w", err)
	}

	switch text := strings.TrimSpace(string(data)); runtime.GOOS {
	case "darwin":
		// osascript prints the image as «data PNGf89504E47...» in hex
		data, err = hex.DecodeString(strings.TrimSuffix(strings.TrimPrefix(text, "«data PNGf"), "»"))
	case "windows":
		data, err = base64.StdEncoding.DecodeString(text)
	}

	if err != nil {
		return "", fmt.Errorf("failed to read the clipboard image: %w", err)
	}

	f, err := os.CreateTemp("", "clipboard-*.png")
	if err != nil {
		return "", fmt.Errorf("failed to save the clipboard image: %w", err)
	}

	_, err = f.Write(data)
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}

	if err != nil {
		os.Remove(f.Name()) //nolint:errcheck
		return "", fmt.Errorf("failed to save the clipboard image: %w", err)
	}

	return f.Name(), nil
}

// openedDir returns the folder of the images that saveImage saves.
func openedDir() string {
	return filepath.Join(os.TempDir(), "friendly-images")
}

// saveImage downloads image at url into a temporary file named with its real extension and returns its path.
// Server sends images without content type, so opening their URL makes browsers download a file instead.
func (s *Service) saveImage(url string) (string, error) {
	data, err := s.download(context.Background(), url)
	if err != nil {
		return "", err
	}

	_, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return "", fmt.Errorf("failed to decode image: %w", err)
	}

	dir := openedDir()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", fmt.Errorf("failed to save image: %w", err)
	}

	path := filepath.Join(dir, fmt.Sprintf("%x.%s", sha256.Sum256([]byte(url)), format))
	if err := os.WriteFile(path, data, 0o600); err != nil {
		return "", fmt.Errorf("failed to save image: %w", err)
	}

	return path, nil
}
