package chatops

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"log/slog"
	"math"
	"mime/multipart"
	"net/textproto"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/image/font"
	"golang.org/x/image/font/gofont/gomedium"
	"golang.org/x/image/font/gofont/goregular"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/math/fixed"
	"golang.org/x/image/vector"
)

// Picture is an image a message carries. Platforms that cannot take it, and
// those that refuse it, get Instead in its place.
type Picture struct {
	PNG []byte
	// Alt says what it shows, for people who do not see it.
	Alt string
	// Instead are lines in a fixed-width font.
	Instead []string
}

// unpictured is the message with its picture's words.
func (msg Message) unpictured() Message {
	if msg.Picture == nil {
		return msg
	}
	p := msg.Picture
	msg.Picture = nil
	if len(p.Instead) > 0 {
		msg.Lines = append(slices.Clone(p.Instead), msg.Lines...)
	}
	return msg
}

// Charts are drawn on a dark panel of their own, which reads the same in a
// light and a dark chat. The size is twice what chats show, for sharp text.
const chartWidth, chartHeight = 1200, 480

var (
	chartBack = color.RGBA{0x17, 0x1a, 0x1f, 0xff}
	chartGrid = color.RGBA{0x2c, 0x31, 0x3a, 0xff}
	chartInk  = color.RGBA{0xf2, 0xf4, 0xf7, 0xff}
	chartSoft = color.RGBA{0xa3, 0xab, 0xb8, 0xff}
	chartLine = color.RGBA{0x00, 0xb4, 0xd0, 0xff}
)

type chartFaces struct{ title, label font.Face }

// chartFonts are parsed once; a face is for one goroutine at a time.
var chartFonts = sync.OnceValues(func() ([2]*opentype.Font, error) {
	medium, err := opentype.Parse(gomedium.TTF)
	if err != nil {
		return [2]*opentype.Font{}, err
	}
	regular, err := opentype.Parse(goregular.TTF)
	return [2]*opentype.Font{medium, regular}, err
})

func newFaces() (chartFaces, error) {
	fonts, err := chartFonts()
	if err != nil {
		return chartFaces{}, err
	}
	title, err := opentype.NewFace(fonts[0], &opentype.FaceOptions{Size: 34, DPI: 72, Hinting: font.HintingFull})
	if err != nil {
		return chartFaces{}, err
	}
	label, err := opentype.NewFace(fonts[1], &opentype.FaceOptions{Size: 24, DPI: 72, Hinting: font.HintingFull})
	return chartFaces{title, label}, err
}

// chartOf is one series over a span of time that ends at To.
type chartOf struct {
	Title   string
	Values  []float64
	Unit    string
	Percent bool
	To      time.Time
	Back    time.Duration
	Zone    *time.Location
}

func (c chartOf) say(v float64) string {
	return strconv.FormatFloat(v, 'f', 1, 64) + c.Unit
}

// niceTop rounds a scale's end up to 1, 2 or 5 times a power of ten.
func niceTop(v float64) float64 {
	if v <= 0 {
		return 1
	}
	p := math.Pow(10, math.Floor(math.Log10(v)))
	for _, n := range []float64{1, 2, 5, 10} {
		if v <= n*p {
			return n * p
		}
	}
	return 10 * p
}

// draw writes the chart as a PNG.
func (c chartOf) draw() ([]byte, error) {
	if len(c.Values) < 2 {
		return nil, errors.New("a chart needs two values")
	}
	faces, err := newFaces()
	if err != nil {
		return nil, err
	}
	img := image.NewRGBA(image.Rect(0, 0, chartWidth, chartHeight))
	draw.Draw(img, img.Bounds(), image.NewUniform(chartBack), image.Point{}, draw.Src)
	measure := func(f font.Face, s string) int { return font.MeasureString(f, s).Ceil() }
	write := func(f font.Face, ink color.Color, s string, x, y int) {
		d := font.Drawer{Dst: img, Src: image.NewUniform(ink), Face: f, Dot: fixed.P(x, y)}
		d.DrawString(s)
	}
	const left, right, top, bottom = 100, 1160, 124, 410
	// The newest value is said beside the title, in the words' own ink.
	now := c.say(c.Values[len(c.Values)-1])
	title := oneLine(c.Title)
	for measure(faces.title, title) > right-40-measure(faces.title, now)-40 && len([]rune(title)) > 4 {
		title = clip(title, len([]rune(title))-2)
	}
	write(faces.title, chartInk, title, 40, 58)
	write(faces.title, chartInk, now, right-measure(faces.title, now), 58)
	write(faces.label, chartSoft, "Low "+c.say(slices.Min(c.Values))+"   High "+c.say(slices.Max(c.Values)), 40, 94)

	high := 100.0
	if !c.Percent {
		high = niceTop(slices.Max(c.Values))
	}
	y := func(v float64) float32 {
		v = min(max(v, 0), high)
		return float32(bottom - v/high*(bottom-top))
	}
	for _, part := range []float64{0, 0.5, 1} {
		at := int(y(high * part))
		draw.Draw(img, image.Rect(left, at, right, at+2), image.NewUniform(chartGrid), image.Point{}, draw.Src)
		s := strconv.FormatFloat(high*part, 'g', 4, 64) + c.Unit
		write(faces.label, chartSoft, s, left-16-measure(faces.label, s), at+8)
	}
	zone := c.Zone
	if zone == nil {
		zone = time.UTC
	}
	form := "15:04"
	if c.Back > 24*time.Hour {
		form = "Jan 2"
	}
	for i := range 5 {
		x := left + (right-left)*i/4
		s := c.To.Add(-c.Back + c.Back*time.Duration(i)/4).In(zone).Format(form)
		w := measure(faces.label, s)
		write(faces.label, chartSoft, s, min(max(x-w/2, left), right-w), bottom+42)
	}

	type point struct{ x, y float32 }
	points := make([]point, len(c.Values))
	for i, v := range c.Values {
		points[i] = point{left + float32(right-left)*float32(i)/float32(len(c.Values)-1), y(v)}
	}
	fill := func(ink color.Color, path func(z *vector.Rasterizer)) {
		z := vector.NewRasterizer(chartWidth, chartHeight)
		path(z)
		z.Draw(img, img.Bounds(), image.NewUniform(ink), image.Point{})
	}
	fill(color.NRGBA{chartLine.R, chartLine.G, chartLine.B, 0x2e}, func(z *vector.Rasterizer) {
		z.MoveTo(points[0].x, bottom)
		for _, p := range points {
			z.LineTo(p.x, p.y)
		}
		z.LineTo(points[len(points)-1].x, bottom)
		z.ClosePath()
	})
	disc := func(z *vector.Rasterizer, p point, r float32) {
		const k = 0.5523
		z.MoveTo(p.x+r, p.y)
		z.CubeTo(p.x+r, p.y+k*r, p.x+k*r, p.y+r, p.x, p.y+r)
		z.CubeTo(p.x-k*r, p.y+r, p.x-r, p.y+k*r, p.x-r, p.y)
		z.CubeTo(p.x-r, p.y-k*r, p.x-k*r, p.y-r, p.x, p.y-r)
		z.CubeTo(p.x+k*r, p.y-r, p.x+r, p.y-k*r, p.x+r, p.y)
		z.ClosePath()
	}
	// Each piece of the line is drawn by itself, with a disc at its end, so
	// overlapping pieces cannot cancel each other out.
	const half = 2.5
	for i := 1; i < len(points); i++ {
		a, b := points[i-1], points[i]
		dx, dy := float64(b.x-a.x), float64(b.y-a.y)
		n := math.Hypot(dx, dy)
		if n == 0 {
			continue
		}
		ox, oy := float32(-dy/n*half), float32(dx/n*half)
		fill(chartLine, func(z *vector.Rasterizer) {
			z.MoveTo(a.x+ox, a.y+oy)
			z.LineTo(b.x+ox, b.y+oy)
			z.LineTo(b.x-ox, b.y-oy)
			z.LineTo(a.x-ox, a.y-oy)
			z.ClosePath()
		})
		fill(chartLine, func(z *vector.Rasterizer) { disc(z, b, half) })
	}
	last := points[len(points)-1]
	fill(chartBack, func(z *vector.Rasterizer) { disc(z, last, 12) })
	fill(chartLine, func(z *vector.Rasterizer) { disc(z, last, 8) })
	var out bytes.Buffer
	err = png.Encode(&out, img)
	return out.Bytes(), err
}

// picture is the chart for a message; one that cannot be drawn is its words
// only.
func (c chartOf) picture() *Picture {
	p := &Picture{Alt: clip(c.Title+": now "+c.say(c.Values[len(c.Values)-1])+", low "+c.say(slices.Min(c.Values))+", high "+c.say(slices.Max(c.Values)), 300),
		Instead: []string{spark(thin(c.Values, 40), c.Percent)}}
	var err error
	if p.PNG, err = c.draw(); err != nil {
		slog.Warn("ChatOps: a chart could not be drawn", "error", err)
	}
	return p
}

// thin keeps at most n values, evenly apart, the last among them.
func thin(values []float64, n int) []float64 {
	if len(values) <= n {
		return values
	}
	out := make([]float64, n)
	for i := range out {
		out[i] = values[(len(values)-1)*i/(n-1)]
	}
	return out
}

// upload is a form with files, as a multipart body and its type. fields are
// written in their order.
func upload(fields [][2]string, name string, png []byte) (string, []byte, error) {
	var b bytes.Buffer
	w := multipart.NewWriter(&b)
	for _, f := range fields {
		if err := w.WriteField(f[0], f[1]); err != nil {
			return "", nil, err
		}
	}
	h := textproto.MIMEHeader{}
	h.Set("Content-Disposition", `form-data; name="`+name+`"; filename="chart.png"`)
	h.Set("Content-Type", "image/png")
	part, err := w.CreatePart(h)
	if err == nil {
		_, err = part.Write(png)
	}
	if err == nil {
		err = w.Close()
	}
	return w.FormDataContentType(), b.Bytes(), err
}

// Discord takes the message and its files in one form.
func (m *Module) discordSend(ctx context.Context, c Connection, method, address string, headers map[string]string, msg Message, more map[string]any, out any) error {
	write := func(msg Message) map[string]any {
		body := discordMessage(msg)
		for k, v := range more {
			body[k] = v
		}
		return body
	}
	if msg.Picture != nil && len(msg.Picture.PNG) > 0 {
		b, err := json.Marshal(write(msg))
		if err != nil {
			return err
		}
		kind, form, err := upload([][2]string{{"payload_json", string(b)}}, "files[0]", msg.Picture.PNG)
		if err != nil {
			return err
		}
		if err = m.send(ctx, c, method, address, headers, kind, form, out); err == nil {
			return nil
		}
		// Without the Attach Files permission the message goes as text.
		slog.WarnContext(ctx, "ChatOps: a picture was refused, sending its words", "connection", c.ID, "error", err)
	}
	return m.call(ctx, c, method, address, headers, write(msg.unpictured()), out)
}

// slackPicture uploads a picture and answers its block, nil when Slack does
// not take it (the bot needs the files:write scope).
func (m *Module) slackPicture(ctx context.Context, c Connection, p *Picture) map[string]any {
	if p == nil || len(p.PNG) == 0 {
		return nil
	}
	auth := bearer(c.secrets["botToken"])
	base := m.address(c, slackAPI)
	fail := func(err error) map[string]any {
		slog.WarnContext(ctx, "ChatOps: a picture was refused, sending its words", "connection", c.ID, "error", err)
		return nil
	}
	var to struct {
		OK     bool   `json:"ok"`
		Error  string `json:"error"`
		URL    string `json:"upload_url"`
		FileID string `json:"file_id"`
	}
	form := url.Values{"filename": {"chart.png"}, "length": {strconv.Itoa(len(p.PNG))}, "alt_txt": {p.Alt}}
	if err := m.send(ctx, c, "POST", base+"/files.getUploadURLExternal", auth, "application/x-www-form-urlencoded", []byte(form.Encode()), &to); err != nil {
		return fail(err)
	}
	if !to.OK {
		return fail(errors.New(clip(to.Error, 100)))
	}
	u, err := url.Parse(to.URL)
	if err != nil || (m.Hosts[c.Provider] == "" && (u.Scheme != "https" || !strings.HasSuffix(u.Hostname(), ".slack.com"))) {
		return fail(errors.New("the upload address is not Slack's"))
	}
	if err := m.send(ctx, c, "POST", to.URL, nil, "application/octet-stream", p.PNG, nil); err != nil {
		return fail(err)
	}
	if _, err := m.slack(ctx, c, "files.completeUploadExternal", map[string]any{"files": []map[string]string{{"id": to.FileID, "title": "Chart"}}}); err != nil {
		return fail(err)
	}
	return map[string]any{"type": "image", "slack_file": map[string]string{"id": to.FileID}, "alt_text": p.Alt}
}

// slackSend posts or changes a message. A picture that was just uploaded may
// not be ready for a moment, so the message is tried again before it goes
// with the picture's words.
func (m *Module) slackSend(ctx context.Context, c Connection, method string, msg Message, more map[string]any) (string, error) {
	send := func(msg Message, block map[string]any) (string, error) {
		body := slackMessage(msg, block)
		for k, v := range more {
			body[k] = v
		}
		return m.slack(ctx, c, method, body)
	}
	if block := m.slackPicture(ctx, c, msg.Picture); block != nil {
		plain := msg
		plain.Picture = nil
		for try := range 4 {
			ts, err := send(plain, block)
			if err == nil {
				return ts, nil
			}
			if !strings.Contains(err.Error(), "invalid_blocks") {
				return "", err
			}
			if try < 3 {
				select {
				case <-ctx.Done():
					return "", ctx.Err()
				case <-time.After(m.pause()):
				}
			}
		}
	}
	return send(msg.unpictured(), nil)
}

// pause is how long to wait for a picture; tests do not wait.
func (m *Module) pause() time.Duration {
	if m.Client != nil {
		return time.Millisecond
	}
	return 1500 * time.Millisecond
}

// telegramSend sends a message, as a picture's caption when it has one.
func (m *Module) telegramSend(ctx context.Context, c Connection, msg Message, more map[string]any) (string, error) {
	if msg.Picture != nil && len(msg.Picture.PNG) > 0 {
		body := telegramMessage(msg, 1000)
		buttons, err := json.Marshal(body["reply_markup"])
		if err != nil {
			return "", err
		}
		fields := [][2]string{{"caption", body["text"].(string)}, {"reply_markup", string(buttons)}}
		for k, v := range more {
			if s, ok := v.(string); ok {
				fields = append(fields, [2]string{k, s})
				continue
			}
			b, err := json.Marshal(v)
			if err != nil {
				return "", err
			}
			fields = append(fields, [2]string{k, string(b)})
		}
		kind, form, err := upload(fields, "photo", msg.Picture.PNG)
		if err != nil {
			return "", err
		}
		id, err := m.telegramForm(ctx, c, "sendPhoto", kind, form)
		if err == nil {
			return id, nil
		}
		slog.WarnContext(ctx, "ChatOps: a picture was refused, sending its words", "connection", c.ID, "error", err)
	}
	body := telegramMessage(msg.unpictured(), 3900)
	for k, v := range more {
		body[k] = v
	}
	return m.telegram(ctx, c, "sendMessage", body)
}

// mattermostPicture uploads a picture to a channel and answers its file ID,
// "" when it is not taken.
func (m *Module) mattermostPicture(ctx context.Context, c Connection, channel string, p *Picture) string {
	if p == nil || len(p.PNG) == 0 {
		return ""
	}
	kind, form, err := upload([][2]string{{"channel_id", channel}}, "files", p.PNG)
	var out struct {
		Files []struct {
			ID string `json:"id"`
		} `json:"file_infos"`
	}
	if err == nil {
		err = m.send(ctx, c, "POST", m.address(c, "")+"/api/v4/files", bearer(c.secrets["botToken"]), kind, form, &out)
	}
	if err != nil || len(out.Files) == 0 {
		slog.WarnContext(ctx, "ChatOps: a picture was refused, sending its words", "connection", c.ID, "error", err)
		return ""
	}
	return out.Files[0].ID
}

// matrixPicture uploads a picture and sends it to a room as a message of its
// own; false when it was not taken.
func (m *Module) matrixPicture(ctx context.Context, c Connection, room, thread string, p *Picture) bool {
	if p == nil || len(p.PNG) == 0 {
		return false
	}
	var out struct {
		URI string `json:"content_uri"`
	}
	err := m.send(ctx, c, "POST", m.address(c, "")+"/_matrix/media/v3/upload?filename=chart.png", bearer(c.secrets["asToken"]), "image/png", p.PNG, &out)
	if err == nil && !strings.HasPrefix(out.URI, "mxc://") {
		err = errors.New("the homeserver gave no address")
	}
	if err == nil {
		content := map[string]any{"msgtype": "m.image", "body": p.Alt, "filename": "chart.png", "url": out.URI, "m.mentions": map[string]any{},
			"info": map[string]any{"mimetype": "image/png", "size": len(p.PNG), "w": chartWidth, "h": chartHeight}}
		_, err = m.matrixEvent(ctx, c, room, thread, "", content)
	}
	if err != nil {
		slog.WarnContext(ctx, "ChatOps: a picture was refused, sending its words", "connection", c.ID, "error", err)
	}
	return err == nil
}

// sampleChart is the chart of a design's test.
func sampleChart(now time.Time, zone *time.Location) *Picture {
	values := make([]float64, 120)
	for i := range values {
		x := float64(i) / 119
		values[i] = 58 + 33*x*x + 4*math.Sin(x*18)
	}
	return chartOf{Title: "example-server Disk, Last 6h", Values: values, Unit: "%", Percent: true, To: now, Back: 6 * time.Hour, Zone: zone}.picture()
}
