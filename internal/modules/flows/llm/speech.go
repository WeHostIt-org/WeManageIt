package llm

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
)

// SpeechProviderNames are the Credential types of providers that read a
// text aloud. OpenAI is not among them: its speech models end on 6 January
// 2027, and what follows them is only for live conversations.
func SpeechProviderNames() []string { return []string{"ai_gemini", "ai_openai_compatible"} }

// SpeechModels are a provider's models to suggest, the usual one first.
func SpeechModels(provider string) []string {
	if provider == "ai_gemini" {
		return []string{"gemini-3.8-flash-tts", "gemini-3.8-flash-lite-tts"}
	}
	return []string{}
}

// SpeechVoices are a provider's voices to suggest.
func SpeechVoices(provider string) []string {
	if provider == "ai_gemini" {
		return strings.Fields("Kore Puck Zephyr Charon Leda Orus Aoede Callirrhoe Autonoe Enceladus Iapetus Umbriel Algieba Despina Erinome Algenib Rasalgethi Laomedeia Achernar Alnilam Schedar Gacrux Pulcherrima Achird Zubenelgenubi Vindemiatrix Sadachbia Sadaltager Sulafat Fenrir")
	}
	return []string{}
}

// SpeechRequest is a text to read aloud.
type SpeechRequest struct {
	Text, Voice string
	// Style is how, such as "calm and warm"; empty is plain.
	Style string
}

// maxSpeechReply is the most one answer with speech may be: about 15
// minutes.
const maxSpeechReply = 64 << 20

// GenerateSpeech reads a text aloud. The sound is WAV or MP3.
func GenerateSpeech(ctx context.Context, p Provider, baseURL, model string, doer Doer, req SpeechRequest) (Image, Usage, error) {
	base, err := baseOf(p, baseURL)
	if err != nil {
		return Image{}, Usage{}, err
	}
	if strings.TrimSpace(model) == "" || strings.TrimSpace(req.Voice) == "" {
		return Image{}, Usage{}, errors.New("choose a model and a voice")
	}
	var body map[string]any
	path := base + "/audio/speech"
	switch {
	case p.API == "gemini":
		part := map[string]any{"text": req.Text}
		if req.Style != "" {
			part["speech_metadata"] = map[string]any{"style": req.Style}
		}
		body = map[string]any{"contents": []any{map[string]any{"role": "user", "parts": []any{part}}},
			"generationConfig": map[string]any{"responseModalities": []string{"AUDIO"}, "speechConfig": map[string]any{"voiceConfig": map[string]any{"voice": req.Voice}}}}
		path = fmt.Sprintf("%s/models/%s:generateContent", base, url.PathEscape(model))
	case p.Name == "ai_openai_compatible":
		body = map[string]any{"model": model, "voice": req.Voice, "input": req.Text, "response_format": "mp3"}
		if req.Style != "" {
			body["instructions"] = req.Style
		}
	default:
		return Image{}, Usage{}, fmt.Errorf("%s does not read aloud here; use a Gemini or OpenAI-compatible Credential", p.Title)
	}
	raw, _ := json.Marshal(body)
	hr, err := http.NewRequestWithContext(ctx, "POST", path, bytes.NewReader(raw))
	if err != nil {
		return Image{}, Usage{}, err
	}
	hr.Header.Set("Content-Type", "application/json")
	hr.GetBody = func() (io.ReadCloser, error) { return io.NopCloser(bytes.NewReader(raw)), nil }
	res, err := doer.Do(hr)
	if err != nil {
		return Image{}, Usage{}, err
	}
	defer res.Body.Close()
	if res.StatusCode/100 != 2 {
		return Image{}, Usage{}, httpError(p.Title, res)
	}
	data, err := io.ReadAll(io.LimitReader(res.Body, maxSpeechReply+1))
	if err != nil {
		return Image{}, Usage{}, err
	}
	if len(data) > maxSpeechReply {
		return Image{}, Usage{}, fmt.Errorf("%s's answer is too long", p.Title)
	}
	var usage Usage
	mime := ""
	if p.API == "gemini" {
		var out struct {
			Candidates []struct {
				Content struct {
					Parts []struct {
						Inline *struct {
							MIME string `json:"mimeType"`
							Data string `json:"data"`
						} `json:"inlineData"`
					} `json:"parts"`
				} `json:"content"`
			} `json:"candidates"`
			Usage struct {
				Input  int64 `json:"promptTokenCount"`
				Output int64 `json:"candidatesTokenCount"`
			} `json:"usageMetadata"`
		}
		if err = json.Unmarshal(data, &out); err != nil {
			return Image{}, Usage{}, fmt.Errorf("%s's answer is not valid: %w", p.Title, err)
		}
		usage, data = Usage{Input: out.Usage.Input, Output: out.Usage.Output}, nil
		for _, c := range out.Candidates {
			for _, x := range c.Content.Parts {
				if x.Inline != nil && data == nil {
					if data, err = base64.StdEncoding.DecodeString(x.Inline.Data); err != nil {
						return Image{}, usage, fmt.Errorf("%s's sound is not valid", p.Title)
					}
					mime = strings.ToLower(x.Inline.MIME)
				}
			}
		}
	}
	switch {
	case len(data) > 12 && string(data[:4]) == "RIFF":
		return Image{Data: data, MIME: "audio/wav"}, usage, nil
	case len(data) > 3 && (string(data[:3]) == "ID3" || data[0] == 0xff && data[1]&0xe0 == 0xe0):
		return Image{Data: data, MIME: "audio/mpeg"}, usage, nil
	case len(data) > 1 && (strings.Contains(mime, "l16") || strings.Contains(mime, "pcm")):
		return Image{Data: wav(data, 24000), MIME: "audio/wav"}, usage, nil
	}
	return Image{}, usage, fmt.Errorf("%s gave no sound", p.Title)
}

// wav puts a header before one channel of 16-bit samples.
func wav(pcm []byte, rate uint32) []byte {
	b := bytes.NewBuffer(make([]byte, 0, len(pcm)+44))
	put := func(v any) { _ = binary.Write(b, binary.LittleEndian, v) }
	b.WriteString("RIFF")
	put(uint32(len(pcm) + 36))
	b.WriteString("WAVEfmt ")
	put(uint32(16))
	put([]uint16{1, 1})
	put([]uint32{rate, rate * 2})
	put([]uint16{2, 16})
	b.WriteString("data")
	put(uint32(len(pcm)))
	b.Write(pcm)
	return b.Bytes()
}
