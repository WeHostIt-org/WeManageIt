package ai

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"time"

	"wemanageit/internal/modules/flows/llm"
	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
)

// Drawing is a helper that answers with pictures (docs/AI.md, "Helpers"):
// under the same permission engine, policy, keys, limits and usage as the
// others, with a provider that makes pictures.

// ImageMaker is a provider a person may make pictures with.
type ImageMaker struct {
	Provider string `json:"provider"`
	Title    string `json:"title"`
	// Locality is local or cloud.
	Locality string `json:"locality"`
	// Models are suggestions; any image model of the provider works.
	Models []ImageModel `json:"models"`
	// Starts says it can start from other pictures.
	Starts bool `json:"starts"`
	// Usable says the caller may use it now; Why says why not.
	Usable bool   `json:"usable"`
	Why    string `json:"why,omitempty"`
}

// ImageModel is an image model with what one square picture costs, about.
type ImageModel struct {
	Model string `json:"model"`
	// Micros is in millionths of a dollar; null without a price.
	Micros *int64 `json:"micros"`
}

// DrawCall asks for pictures.
type DrawCall struct {
	User                      platform.User
	Feature, Node, Capability string
	Provider, Model           string
	Request                   llm.ImageRequest
}

// pictureTokens is about what a picture of a million pixels counts, for
// prices shown and limits held before a call.
const pictureTokens = 1300

func drawCost(p llm.Price, r llm.ImageRequest) (int64, int64) {
	n := int64(max(r.Count, 1))
	in := int64(len(r.Prompt)/4) + helperFileTokens*int64(len(r.Pictures))
	return p.Cost(llm.Usage{Input: in * n, Output: pictureTokens * n}), (in + pictureTokens) * n
}

// ImageMakers lists the providers that make pictures, for a person.
func (m *Module) ImageMakers(ctx context.Context, u platform.User) []ImageMaker {
	out := []ImageMaker{}
	views, err := m.providerViews(ctx, u, false)
	if err != nil || tenant.Of(ctx) != tenant.Platform {
		return out
	}
	for _, v := range views {
		if !slices.Contains(llm.ImageProviderNames(), v.Name) {
			continue
		}
		x := ImageMaker{Provider: v.Name, Title: v.Title, Locality: v.Locality, Usable: v.EnabledForMe, Why: v.Why, Models: []ImageModel{}, Starts: v.Name != "ai_xai"}
		if x.Usable {
			if _, err := m.ResolveKey(ctx, u.ID, v.Name); err != nil {
				x.Usable, x.Why = false, err.Error()
			}
		}
		for _, name := range llm.ImageModels(v.Name) {
			im := ImageModel{Model: name}
			if p, ok := m.priceOf(ctx, v.Name, name); ok {
				c, _ := drawCost(p, llm.ImageRequest{})
				im.Micros = &c
			}
			x.Models = append(x.Models, im)
		}
		out = append(out, x)
	}
	return out
}

// Draw makes pictures for a person. Errors that are the policy's or the
// person's to fix are Refusals, as with Help. A failed call is never sent
// again here: it may have been billed.
func (m *Module) Draw(ctx context.Context, c DrawCall) ([]llm.Image, error) {
	if !slices.Contains(llm.ImageProviderNames(), c.Provider) {
		return nil, refuse("no provider", "choose an AI provider that makes pictures")
	}
	var images []llm.Image
	err := m.make(ctx, making{c.User, c.Feature, c.Node, c.Capability, c.Provider, c.Model}, func(p llm.Price) (int64, int64) { return drawCost(p, c.Request) },
		func(ctx context.Context, p llm.Provider, base string, doer llm.Doer) (llm.Usage, error) {
			var usage llm.Usage
			var err error
			images, usage, err = llm.GenerateImages(ctx, p, base, c.Model, doer, c.Request)
			return usage, err
		})
	if err != nil {
		return nil, err
	}
	return images, nil
}

// SpeakCall asks for a text to be read aloud.
type SpeakCall struct {
	User                      platform.User
	Feature, Node, Capability string
	Provider, Model           string
	Request                   llm.SpeechRequest
}

// speechTokens is about what a second of speech counts.
const speechTokens = 25

// Speak reads a text aloud for a person, under the same rules as Draw.
func (m *Module) Speak(ctx context.Context, c SpeakCall) (llm.Image, error) {
	if !slices.Contains(llm.SpeechProviderNames(), c.Provider) {
		return llm.Image{}, refuse("no provider", "choose an AI provider that speaks")
	}
	var sound llm.Image
	err := m.make(ctx, making{c.User, c.Feature, c.Node, c.Capability, c.Provider, c.Model}, func(p llm.Price) (int64, int64) {
		// People speak about 15 characters a second.
		in, out := int64(len(c.Request.Text)/4), int64(len(c.Request.Text)/15+1)*speechTokens
		return p.Cost(llm.Usage{Input: in, Output: out}), in + out
	}, func(ctx context.Context, p llm.Provider, base string, doer llm.Doer) (llm.Usage, error) {
		var usage llm.Usage
		var err error
		sound, usage, err = llm.GenerateSpeech(ctx, p, base, c.Model, doer, c.Request)
		return usage, err
	})
	if err != nil {
		return llm.Image{}, err
	}
	return sound, nil
}

// Speaker is a provider a person may have texts read aloud with.
type Speaker struct {
	Provider string `json:"provider"`
	Title    string `json:"title"`
	Locality string `json:"locality"`
	// Models and Voices are suggestions; a compatible server has its own.
	Models []string `json:"models"`
	Voices []string `json:"voices"`
	Usable bool     `json:"usable"`
	Why    string   `json:"why,omitempty"`
}

// Speakers lists the providers that speak, for a person.
func (m *Module) Speakers(ctx context.Context, u platform.User) []Speaker {
	out := []Speaker{}
	views, err := m.providerViews(ctx, u, false)
	if err != nil || tenant.Of(ctx) != tenant.Platform {
		return out
	}
	for _, v := range views {
		if !slices.Contains(llm.SpeechProviderNames(), v.Name) {
			continue
		}
		x := Speaker{Provider: v.Name, Title: v.Title, Locality: v.Locality, Usable: v.EnabledForMe, Why: v.Why, Models: llm.SpeechModels(v.Name), Voices: llm.SpeechVoices(v.Name)}
		if x.Usable {
			if _, err := m.ResolveKey(ctx, u.ID, v.Name); err != nil {
				x.Usable, x.Why = false, err.Error()
			}
		}
		out = append(out, x)
	}
	return out
}

// making is who makes something with which model, and for what.
type making struct {
	user                      platform.User
	feature, node, capability string
	provider, model           string
}

// make runs a call that answers with a file: it checks permissions, policy,
// keys and limits, holds what the call may cost, and records what it did.
func (m *Module) make(ctx context.Context, c making, cost func(llm.Price) (micros, tokens int64), call func(ctx context.Context, p llm.Provider, base string, doer llm.Doer) (llm.Usage, error)) error {
	if tenant.Of(ctx) != tenant.Platform {
		return refuse("not in tenants", "AI helpers are not available inside tenants")
	}
	if d := m.Decide(ctx, Question{UserID: c.user.ID, Node: c.node, Capability: c.capability}); !d.Allowed {
		return refuse("permissions", "AI is not allowed here: %s", d.Reason)
	}
	prov, ok := llm.ProviderOf(c.provider)
	if !ok {
		return refuse("no provider", "choose an AI provider")
	}
	local, err := m.authorize(ctx, Call{UserID: c.user.ID, Provider: c.provider, Model: c.model, Feature: c.feature})
	if err != nil {
		return err
	}
	key, err := m.ResolveKey(ctx, c.user.ID, c.provider)
	if err != nil {
		return err
	}
	pp, err := m.providerPolicy(ctx, c.provider)
	if err != nil {
		return errors.New("could not read the AI policy")
	}
	settings, err := m.assistantSettings(ctx, nil)
	if err != nil {
		return errors.New("could not read the assistant settings")
	}
	end, err := m.startHelper(ctx, settings, c.user.ID, c.provider, c.model, "")
	if err != nil {
		if errors.Is(err, ErrRefused) {
			return err
		}
		return errors.New("could not start the AI helper")
	}
	defer end()
	price, priced := m.priceOf(ctx, c.provider, c.model)
	release, err := m.Charge(ctx, c.user.ID, c.provider, priced)
	if err != nil {
		return err
	}
	defer release()
	micros, tokens := cost(price)
	releaseShared, err := m.chargeShared(ctx, c.user.ID, priced, tokens, micros)
	if err != nil {
		return err
	}
	defer releaseShared()
	callCtx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	usage, err := call(callCtx, prov, endpointOf(pp), m.keyDoer(prov.API, key.Key, local))
	if err == nil || usage.Total() > 0 {
		var spent int64
		if priced {
			spent = price.Cost(usage)
		}
		m.Record(context.WithoutCancel(ctx), c.user.ID, c.provider, c.model, c.feature, usage, spent, priced)
	}
	if err != nil {
		err = scrub(err, key.Key)
		slog.WarnContext(ctx, "AI could not make a file", "feature", c.feature, "provider", c.provider, "error", err)
	}
	return err
}
