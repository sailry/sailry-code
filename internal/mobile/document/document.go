// Package document resolves and renders read-only documents from a paired
// computer. Rendered content never receives a controller or a local path.
package document

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"path"
	"strings"
	"unicode/utf8"

	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/mobile/wire"
	"github.com/sailry/sailry-harness/sdk/mobile"
	_ "golang.org/x/image/webp"
)

const (
	MaxHTML  = 512 << 10
	MaxText  = 64 << 10
	maxImage = 16 << 20
)

// Source identifies one captured revision on the current connection.
type Source = mobile.Delivery

type Format uint8

const (
	Unknown Format = iota
	Text
	Markdown
	HTML
	Image
	Vector
	Movie
)

func Type(name, mediaType string) Format {
	mime, _, _ := strings.Cut(strings.ToLower(mediaType), ";")
	switch strings.TrimSpace(mime) {
	case "text/html", "application/xhtml+xml":
		return HTML
	case "text/markdown", "text/x-markdown":
		return Markdown
	case "video/mp4", "video/webm", "video/quicktime":
		return Movie
	case "image/svg+xml":
		return Vector
	case "image/jpeg", "image/png", "image/gif", "image/webp":
		return Image
	}
	switch strings.ToLower(path.Ext(name)) {
	case ".html", ".htm":
		return HTML
	case ".md", ".markdown", ".mdown":
		return Markdown
	case ".jpg", ".jpeg", ".png", ".gif", ".webp":
		return Image
	case ".mp4", ".m4v", ".webm", ".mov":
		return Movie
	case ".svg":
		return Vector
	case ".txt", ".json", ".log", ".yaml", ".yml", ".go", ".ts", ".rs", ".py", ".js", ".tsx", ".css", ".xml", ".csv", ".toml", ".sh", ".java", ".kt", ".swift", ".sql", ".c", ".h", ".cpp", ".dart", ".vue", ".ini":
		return Text
	}
	if strings.HasPrefix(mime, "text/") {
		return Text
	}
	return Unknown
}

func (f Format) IsMarkup() bool { return f == HTML || f == Markdown }

func (f Format) Limit() int64 {
	switch f {
	case HTML, Vector:
		return MaxHTML
	case Movie:
		return 12 << 20
	case Image:
		return maxImage
	case Markdown, Text:
		return MaxText
	}
	return 0
}

type Content struct {
	Format                  Format
	FileRevision, FileStamp string
	FileSize                int64
	Text                    string
	Video                   []byte
	Bitmap                  *ui.Bitmap
	Vector                  *ui.SVG
}

// Thumbnail enforces the negotiated edge before decoding, so an original
// image can never be mistaken for its small preview.
func Thumbnail(data []byte) *ui.Bitmap {
	return bitmap(data, 480, true)
}

func bitmap(data []byte, side int, thumbnail bool) *ui.Bitmap {
	config, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || config.Height <= 0 || config.Width <= 0 || config.Width > maxImage/config.Height || thumbnail && max(config.Width, config.Height) > side {
		return nil
	}
	pic, _ := ui.DecodeBitmapScaled(data, side)
	return pic
}

func ValidText(data []byte) bool { return utf8.Valid(data) && bytes.IndexByte(data, 0) < 0 }

var ErrUnavailable = errors.New("document unavailable")
var ErrPreviewTooLarge = fmt.Errorf("%w: preview too large", ErrUnavailable)

func Read(ctx context.Context, c wire.Client, s Source) (Content, error) {
	if err := ctx.Err(); err != nil {
		return Content{}, err
	}
	if c == nil {
		return Content{}, ErrUnavailable
	}
	if s.ArtifactID != "" {
		return readArtifact(ctx, c, s)
	}
	f := Type(s.Path, s.MediaType)
	if f.IsMarkup() && s.Size > f.Limit() {
		return Content{}, ErrPreviewTooLarge
	}
	if s.Path == "" || s.Size < 0 || s.Size > f.Limit() || f == Unknown {
		return Content{}, ErrUnavailable
	}
	return readFile(ctx, c, s, f, 1600, f.Limit())
}

func readFile(ctx context.Context, c wire.Client, s Source, f Format, side int, limit int64) (Content, error) {
	var buf bytes.Buffer
	desc, err := wire.DownloadPublished(ctx, c, s.Session, s.Worktree, s.Path, s.FileRevision, limit, &buf)
	if errors.Is(err, wire.ErrFileTooLarge) {
		if f.IsMarkup() {
			return Content{}, ErrPreviewTooLarge
		}
		return Content{}, ErrUnavailable
	}
	if err != nil {
		return Content{}, err
	}
	size, ok := wire.Integer(desc["size"])
	if !ok || size != int64(buf.Len()) || size > limit {
		return Content{}, ErrUnavailable
	}
	body := Content{Format: f, FileRevision: wire.String(desc, "revision"), FileStamp: wire.String(desc, "stamp"), FileSize: size}
	switch {
	case f == Image || f == Movie || f == Vector:
		if !decodeVisual(&body, buf.Bytes(), side) {
			return Content{}, ErrUnavailable
		}
	case !ValidText(buf.Bytes()):
		return Content{}, ErrUnavailable
	default:
		body.Text = buf.String()
	}
	return body, nil
}

// Visual decodes an authenticated attachment only while its viewer is open.
func Visual(f Format, data []byte) (Content, error) {
	body := Content{Format: f, FileSize: int64(len(data))}
	if !decodeVisual(&body, data, 1600) {
		return Content{}, ErrUnavailable
	}
	return body, nil
}

func decodeVisual(body *Content, data []byte, side int) bool {
	if len(data) == 0 || int64(len(data)) > body.Format.Limit() {
		return false
	}
	switch body.Format {
	case Image:
		body.Bitmap = bitmap(data, side, false)
		return body.Bitmap != nil
	case Vector:
		if !ValidText(data) {
			return false
		}
		v, err := ui.ParseSVG(data)
		body.Vector = v
		return err == nil && v != nil
	case Movie:
		body.Video = data
		return true
	}
	return false
}

func readArtifact(ctx context.Context, c wire.Client, s Source) (Content, error) {
	if s.Size > MaxHTML {
		return Content{}, ErrPreviewTooLarge
	}
	if s.Session == "" || s.Turn == "" || s.Revision == 0 || s.ArtifactID == "" || s.Size < 0 {
		return Content{}, ErrUnavailable
	}
	body, err := wire.CachedPublication(ctx, c, s.Session, s.Turn, s.ArtifactID, s.Revision, func(ctx context.Context) ([]byte, error) {
		content, err := fetchArtifact(ctx, c, s)
		return []byte(content.Text), err
	})
	if err != nil {
		return Content{}, err
	}
	return Content{Format: HTML, Text: string(body)}, nil
}

func fetchArtifact(ctx context.Context, c wire.Client, s Source) (Content, error) {
	result, err := c.Command(ctx, wire.Object{"kind": "read_artifact", "data": wire.Object{"id": s.ArtifactID, "session": s.Session, "revision": s.Revision}})
	if err != nil {
		return Content{}, err
	}
	if err := ctx.Err(); err != nil {
		return Content{}, err
	}
	data := mobile.ObjectAt(result, "data")
	actual, ok := mobile.Artifact(mobile.ObjectAt(data, "artifact"), s.Session)
	body := wire.String(data, "html")
	if result["kind"] != "artifact" || !ok || actual.ArtifactID != s.ArtifactID || actual.Revision != s.Revision || actual.Turn != s.Turn {
		return Content{}, ErrUnavailable
	}
	if len(body) > MaxHTML {
		return Content{}, ErrPreviewTooLarge
	}
	if !validHTML(body) {
		return Content{}, ErrUnavailable
	}
	return Content{Format: HTML, Text: body}, nil
}

// LookupArtifact resolves an unversioned link, including documents older
// than the loaded chat history. Never use it to retry a stale revision.
func LookupArtifact(ctx context.Context, c wire.Client, session, id string) (Source, error) {
	if session == "" || id == "" || c == nil {
		return Source{}, ErrUnavailable
	}
	items, err := Artifacts(ctx, c, session)
	if err != nil {
		return Source{}, err
	}
	for _, item := range items {
		if item.ArtifactID == id {
			return item, nil
		}
	}
	return Source{}, ErrUnavailable
}

// Artifacts follows the host's stable cursor with a bounded request per page.
// A new revision replaces an older listing without changing its position.
func Artifacts(ctx context.Context, c wire.Client, session string) ([]Source, error) {
	if c == nil || session == "" {
		return nil, ErrUnavailable
	}
	var list []Source
	seen := map[string]int{}
	cursors := map[string]bool{}
	var after any
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		out, err := c.Command(ctx, wire.Object{"kind": "list_artifacts", "data": wire.Object{"session": session, "after": after, "limit": 64}})
		if err != nil {
			return nil, err
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		page := mobile.ObjectAt(out, "data")
		items := wire.Objects(page, "items")
		switch raw := page["items"].(type) {
		case []wire.Object:
		case []any:
			if len(items) != len(raw) {
				return nil, ErrUnavailable
			}
		default:
			return nil, ErrUnavailable
		}
		if out["kind"] != "artifacts" || len(items) > 64 {
			return nil, ErrUnavailable
		}
		for _, item := range items {
			source, ok := mobile.Artifact(item, session)
			if !ok {
				return nil, ErrUnavailable
			}
			if index, found := seen[source.ArtifactID]; found {
				if list[index].Revision < source.Revision {
					list[index] = source
				}
			} else {
				seen[source.ArtifactID] = len(list)
				list = append(list, source)
			}
		}
		if page["next_after"] == nil {
			return list, nil
		}
		cursor := wire.String(page, "next_after")
		if len(items) == 0 || cursor == "" || cursors[cursor] || len(cursors) >= 255 {
			return nil, ErrUnavailable
		}
		cursors[cursor] = true
		after = cursor
	}
}
