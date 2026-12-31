package advertising

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"wemanageit/internal/modules/ai"
	"wemanageit/internal/modules/flows/llm"
	"wemanageit/internal/platform"
)

// Video ads are made of scenes: a picture or video of the library, words on
// it and words read aloud. The script and voice are made here; the browser
// puts them together, so Core needs no video tools.

// Video is a video ad being made.
type Video struct {
	Kept
	Name    string `json:"name"`
	BrandID string `json:"brandId"`
	// Sizes are what is made: story, feed, square, wide or video.
	Sizes  []string `json:"sizes"`
	Scenes []Scene  `json:"scenes"`
	// Voice is who reads: a provider's voice, or empty for none.
	Voice Voice `json:"voice"`
	// Captions show what is said, low on the picture.
	Captions bool `json:"captions"`
	// Music is a sound of the library, and MusicVolume 0 to 100.
	Music       string `json:"music"`
	MusicVolume int    `json:"musicVolume"`
	// Button is the last scene's call to action.
	Button string `json:"button"`
	// Made are the finished videos in the library.
	Made []string `json:"made"`
}

// Scene is one part of a video.
type Scene struct {
	ID string `json:"id"`
	// AssetID is its picture or video.
	AssetID string `json:"assetId"`
	// Shows says what should be seen, for drawing one.
	Shows string `json:"shows"`
	// Words are on the picture, and Say is read aloud.
	Words string `json:"words"`
	Say   string `json:"say"`
	// Seconds is how long it shows; a voice that takes longer makes it so.
	Seconds float64 `json:"seconds"`
	// Move is none, in, out, left or right.
	Move string `json:"move"`
	// Sound is the voice for Say, a file of the library.
	Sound string `json:"sound"`
}

// Voice is a provider's voice.
type Voice struct {
	Provider string `json:"provider"`
	Model    string `json:"model"`
	Name     string `json:"name"`
	Style    string `json:"style"`
}

var moves = []string{"none", "in", "out", "left", "right"}

const mostScenes = 20

func (v *Video) title() string { return v.Name }

func (v *Video) check(ctx context.Context, m *Module, _ *http.Request) error {
	v.Name, v.Button = line(v.Name, 120), line(v.Button, 40)
	v.Voice = Voice{line(v.Voice.Provider, 60), line(v.Voice.Model, 120), line(v.Voice.Name, 120), line(v.Voice.Style, 200)}
	if v.BrandID != "" {
		if _, err := oneKept[Brand](ctx, m, "brand", v.BrandID); err != nil {
			return bad("Choose a brand")
		}
	}
	sizes := []string{}
	for _, s := range v.Sizes {
		if _, ok := shapeOf(s); !ok {
			return bad("There is no size %s", clip(s, 20))
		}
		if !slices.Contains(sizes, s) {
			sizes = append(sizes, s)
		}
	}
	if v.Sizes = sizes; len(sizes) == 0 {
		v.Sizes = []string{"story"}
	}
	if len(v.Scenes) > mostScenes {
		return bad("A video has at most %d scenes", mostScenes)
	}
	if v.Scenes == nil {
		v.Scenes = []Scene{}
	}
	if v.Made == nil {
		v.Made = []string{}
	}
	if len(v.Made) > 100 {
		v.Made = v.Made[len(v.Made)-100:]
	}
	if !between(v.MusicVolume, 0, 100) {
		return bad("Music is 0 to 100 percent loud")
	}
	ids := slices.Clone(v.Made)
	for i := range v.Scenes {
		s := &v.Scenes[i]
		s.ID, s.Shows, s.Words, s.Say = firstOf(line(s.ID, 40), platform.ID()), block(s.Shows, 1000), line(s.Words, 200), block(s.Say, 1000)
		if s.Seconds == 0 {
			s.Seconds = 3
		}
		if !(s.Seconds >= 0.5 && s.Seconds <= 60) {
			return bad("A scene takes half a second to a minute")
		}
		if s.Move = firstOf(s.Move, "none"); !slices.Contains(moves, s.Move) {
			return bad("A picture moves in, out, left, right or not at all")
		}
		ids = append(ids, s.AssetID, s.Sound)
	}
	ids = append(ids, v.Music)
	for _, id := range ids {
		if id != "" && !uuidText.MatchString(id) {
			return bad("Choose pictures, videos and sounds from the library")
		}
	}
	return nil
}

const scriptPrompt = `Write the script of a video ad of about {seconds} seconds with {scenes} scenes.
Brand: """{brand_name}""". Voice of the brand: """{brand_voice}"""
Product: """{product_name}""". About it: """{product_description}"""
Who it is for: """{demographics}""". Their problem: """{pain_points}""". What they want: """{goals}"""
Offer: """{offer}""". Message: """{messaging}"""
Never use these words: {banned_words}
The first scene must hold someone within two seconds, and the last asks for one thing. Use only facts that are given above: no made-up numbers, reviews or promises.
Answer only with JSON: {"name":"a short name","button":"a button of two or three words","scenes":[{"shows":"what is seen, for someone who draws it, without any text in the picture","words":"at most 6 words shown on the picture","say":"one sentence read aloud","seconds":3}]}`

// ScriptInput asks for a script.
type ScriptInput struct {
	Brief
	// Seconds is 6 to 90, and Scenes 2 to 12.
	Seconds int `json:"seconds"`
	Scenes  int `json:"scenes"`
}

// Script is what AI wrote; nothing is saved.
type Script struct {
	Name   string  `json:"name"`
	Button string  `json:"button"`
	Scenes []Scene `json:"scenes"`
	// Banned are the brand's banned words found in it.
	Banned []string `json:"banned"`
}

func (m *Module) writeScript(w http.ResponseWriter, r *http.Request) (any, error) {
	in, ok := input[ScriptInput](w, r)
	if !ok {
		return raw{}, nil
	}
	if in.Seconds == 0 {
		in.Seconds = 15
	}
	if in.Scenes == 0 {
		in.Scenes = max(2, min(12, in.Seconds/3))
	}
	if !between(in.Seconds, 6, 90) || !between(in.Scenes, 2, 12) {
		return nil, bad("Ask for 6 to 90 seconds in 2 to 12 scenes")
	}
	b, err := m.gather(r.Context(), in.Brief, "script")
	if err != nil {
		return nil, err
	}
	v := b.words()
	v["seconds"], v["scenes"] = fmt.Sprint(in.Seconds), fmt.Sprint(in.Scenes)
	res, err := m.ask(r.Context(), platform.CurrentUser(r), "script", createNode, adWriter, fill(firstOf(b.own, scriptPrompt), v), 500+250*in.Scenes)
	if err != nil {
		return nil, err
	}
	var out Script
	if err = fromAI(res.Text, &out); err != nil {
		return nil, err
	}
	all := []string{}
	scenes := []Scene{}
	for i, s := range out.Scenes {
		if len(scenes) == 12 {
			break
		}
		x := Scene{ID: platform.ID(), Shows: block(s.Shows, 1000), Words: line(s.Words, 200), Say: block(s.Say, 1000), Seconds: min(max(s.Seconds, 1), 20), Move: []string{"in", "left", "out", "right"}[i%4]}
		if x.Shows+x.Words+x.Say == "" {
			continue
		}
		scenes, all = append(scenes, x), append(all, x.Words, x.Say)
	}
	if len(scenes) == 0 {
		return nil, &refusal{502, "AI gave no script. Try again, or change the brief"}
	}
	return Script{Name: firstOf(line(out.Name, 120), b.product.Name, b.brand.Name), Button: line(out.Button, 40), Scenes: scenes, Banned: b.brand.neverIn(all...)}, nil
}

func (m *Module) listSpeakers(_ http.ResponseWriter, r *http.Request) (any, error) {
	if m.AI == nil {
		return []ai.Speaker{}, nil
	}
	return m.AI.Speakers(r.Context(), platform.CurrentUser(r)), nil
}

// SpeakInput asks for a text to be read aloud.
type SpeakInput struct {
	Voice Voice  `json:"voice"`
	Text  string `json:"text"`
	Name  string `json:"name"`
}

func (m *Module) speak(w http.ResponseWriter, r *http.Request) (any, error) {
	in, ok := input[SpeakInput](w, r)
	if !ok {
		return raw{}, nil
	}
	if m.AI == nil {
		return nil, &refusal{503, "AI is not available here"}
	}
	text := block(in.Text, 1000)
	if text == "" {
		return nil, bad("Write what to say")
	}
	ctx, u := r.Context(), platform.CurrentUser(r)
	sound, err := m.AI.Speak(ctx, ai.SpeakCall{User: u, Feature: "advertising.speech", Node: createNode, Capability: "propose", Provider: in.Voice.Provider, Model: line(in.Voice.Model, 120),
		Request: llm.SpeechRequest{Text: text, Voice: line(in.Voice.Name, 120), Style: line(in.Voice.Style, 200)}})
	if err != nil {
		if errors.Is(err, ai.ErrRefused) {
			return nil, err
		}
		return nil, &refusal{502, "AI could not read it aloud: " + clip(err.Error(), 300)}
	}
	f, err := m.store(ctx, bytes.NewReader(sound.Data), "audio")
	if err != nil {
		return nil, err
	}
	return m.add(ctx, u, Asset{Name: firstOf(line(in.Name, 200), clip(strings.ReplaceAll(text, "\n", " "), 60)), Source: "made", Body: text, Prompt: "Voice " + line(in.Voice.Name, 120)}, f)
}
