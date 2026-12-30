package llm

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
)

// ImageProviderNames are the Credential types of providers that make
// images.
func ImageProviderNames() []string {
	return []string{"ai_openai", "ai_xai", "ai_gemini", "ai_openai_compatible"}
}

// ImageRequest asks a model for images. Empty settings are the
// provider's defaults.
type ImageRequest struct {
	Prompt string
	Count  int
	// Size is OpenAI's and compatible servers', such as 1536x1024.
	Size string
	// Aspect and Resolution are xAI's and Gemini's, such as 16:9 and 2K.
	Aspect, Resolution string
	// Quality, Format and Background are OpenAI's.
	Quality, Format, Background string
}

// Image is a picture a model made.
type Image struct {
	Data []byte
	MIME string
}

// maxImageReply is the most one answer with images may be.
const maxImageReply = 256 << 20

// GenerateImages makes images with a provider's model. Gemini makes one
// picture a request, so its count is several requests' work: the caller
// asks again for more.
func GenerateImages(ctx context.Context, p Provider, baseURL, model string, doer Doer, req ImageRequest) ([]Image, Usage, error) {
	base, err := baseOf(p, baseURL)
	if err != nil {
		return nil, Usage{}, err
	}
	if strings.TrimSpace(model) == "" {
		return nil, Usage{}, errors.New("choose a model")
	}
	var body map[string]any
	path := base + "/images/generations"
	switch {
	case p.API == "gemini":
		if req.Size != "" || req.Quality != "" || req.Background != "" || req.Format != "" {
			return nil, Usage{}, errors.New("Gemini takes an aspect ratio and a resolution, not a size, quality, background or format")
		}
		cfg := map[string]any{"responseModalities": []string{"TEXT", "IMAGE"}}
		image := map[string]any{}
		if req.Aspect != "" {
			image["aspectRatio"] = req.Aspect
		}
		if req.Resolution != "" {
			image["imageSize"] = strings.ToUpper(req.Resolution)
		}
		if len(image) > 0 {
			cfg["imageConfig"] = image
		}
		body = map[string]any{"contents": gmContents([]Message{Text("user", req.Prompt)}), "generationConfig": cfg}
		path = fmt.Sprintf("%s/models/%s:generateContent", base, url.PathEscape(model))
	case p.Name == "ai_xai":
		if req.Size != "" || req.Quality != "" || req.Background != "" || req.Format != "" {
			return nil, Usage{}, errors.New("xAI takes an aspect ratio and a resolution, not a size, quality, background or format")
		}
		body = map[string]any{"model": model, "prompt": req.Prompt, "n": max(req.Count, 1), "response_format": "b64_json"}
		if req.Aspect != "" {
			body["aspect_ratio"] = req.Aspect
		}
		if req.Resolution != "" {
			body["resolution"] = strings.ToLower(req.Resolution)
		}
	case p.API == "openai" && (p.Name == "ai_openai" || p.Name == "ai_openai_compatible"):
		if req.Aspect != "" || req.Resolution != "" {
			return nil, Usage{}, fmt.Errorf("%s takes a size such as 1536x1024, not an aspect ratio or a resolution", p.Title)
		}
		body = map[string]any{"model": model, "prompt": req.Prompt, "n": max(req.Count, 1)}
		for k, v := range map[string]string{"size": req.Size, "quality": req.Quality, "output_format": req.Format, "background": req.Background} {
			if v != "" {
				body[k] = v
			}
		}
		if p.Name == "ai_openai_compatible" {
			// OpenAI's own image models always answer with the picture;
			// other servers give an address unless asked.
			body["response_format"] = "b64_json"
		}
	default:
		return nil, Usage{}, fmt.Errorf("%s makes no images; use an OpenAI, xAI, Gemini or OpenAI-compatible Credential", p.Title)
	}
	raw, _ := json.Marshal(body)
	hr, err := http.NewRequestWithContext(ctx, "POST", path, bytes.NewReader(raw))
	if err != nil {
		return nil, Usage{}, err
	}
	hr.Header.Set("Content-Type", "application/json")
	hr.GetBody = func() (io.ReadCloser, error) { return io.NopCloser(bytes.NewReader(raw)), nil }
	res, err := doer.Do(hr)
	if err != nil {
		return nil, Usage{}, err
	}
	defer res.Body.Close()
	if res.StatusCode/100 != 2 {
		return nil, Usage{}, httpError(p.Title, res)
	}
	read := io.LimitReader(res.Body, maxImageReply)
	if p.API == "gemini" {
		return geminiImages(read)
	}
	var out struct {
		Data []struct {
			B64 string `json:"b64_json"`
			URL string `json:"url"`
		} `json:"data"`
		Usage struct {
			Input  int64 `json:"input_tokens"`
			Output int64 `json:"output_tokens"`
		} `json:"usage"`
	}
	if err := json.NewDecoder(read).Decode(&out); err != nil {
		return nil, Usage{}, fmt.Errorf("%s's answer is not valid: %w", p.Title, err)
	}
	usage := Usage{Input: out.Usage.Input, Output: out.Usage.Output}
	var images []Image
	for _, d := range out.Data {
		if d.B64 == "" {
			if d.URL != "" {
				return nil, usage, fmt.Errorf("%s answered with an address instead of the picture; choose a server that supports response_format b64_json", p.Title)
			}
			continue
		}
		img, err := decodeImage(d.B64, "")
		if err != nil {
			return nil, usage, err
		}
		images = append(images, img)
	}
	if len(images) == 0 {
		return nil, usage, fmt.Errorf("%s gave no picture", p.Title)
	}
	return images, usage, nil
}

func geminiImages(r io.Reader) ([]Image, Usage, error) {
	var reply gmReply
	if err := json.NewDecoder(r).Decode(&reply); err != nil {
		return nil, Usage{}, fmt.Errorf("Gemini's answer is not valid: %w", err)
	}
	u := reply.UsageMetadata
	usage := Usage{Input: u.PromptTokenCount - u.CachedContentTokenCount, Output: u.CandidatesTokenCount + u.ThoughtsTokenCount, CacheRead: u.CachedContentTokenCount}
	var images []Image
	said, finish := "", ""
	for _, c := range reply.Candidates {
		finish = c.FinishReason
		for _, p := range c.Content.Parts {
			if p.Thought {
				continue
			}
			said += p.Text
			if p.InlineData == nil {
				continue
			}
			img, err := decodeImage(p.InlineData.Data, p.InlineData.MimeType)
			if err != nil {
				return nil, usage, err
			}
			images = append(images, img)
		}
	}
	if len(images) == 0 {
		why := strings.TrimSpace(said)
		if reply.PromptFeedback != nil && reply.PromptFeedback.BlockReason != "" {
			why = "the prompt was blocked: " + reply.PromptFeedback.BlockReason
		} else if why == "" {
			why = finish
		}
		if len(why) > 300 {
			why = strings.ToValidUTF8(why[:300], "") + "…"
		}
		return nil, usage, fmt.Errorf("Gemini gave no picture (%s)", why)
	}
	return images, usage, nil
}

// decodeImage reads a base64 picture; its type is told by its first
// bytes where the provider does not say.
func decodeImage(b64, mime string) (Image, error) {
	b, err := base64.StdEncoding.DecodeString(b64)
	if err != nil || len(b) == 0 {
		return Image{}, errors.New("the picture the provider sent is not valid")
	}
	sniffed := http.DetectContentType(b)
	if strings.HasPrefix(sniffed, "image/") {
		return Image{Data: b, MIME: sniffed}, nil
	}
	if strings.HasPrefix(mime, "image/") {
		return Image{Data: b, MIME: mime}, nil
	}
	return Image{}, errors.New("the provider sent a file that is not a picture")
}
