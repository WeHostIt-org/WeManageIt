package flows

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"path"
	"strings"
	"time"

	"wemanageit/internal/modules/flows/llm"
	"wemanageit/internal/s3"
)

// Generate Image makes pictures with a model provider's Credential and
// keeps each as a file of the run, or in an S3 bucket the node names.

func init() { registerNode(imageNode{}) }

type imageNode struct{}

const (
	maxImages     = 10
	imageTimeout  = 5 * time.Minute
	defaultImages = "images/{{ $execution.id }}"
)

var (
	imageStores     = []string{"run", "bucket"}
	imageQualities  = []string{"", "low", "medium", "high"}
	imageFormats    = []string{"", "png", "jpeg", "webp"}
	imageGrounds    = []string{"", "opaque", "transparent"}
	imageExtensions = map[string]string{"image/png": ".png", "image/jpeg": ".jpg", "image/webp": ".webp", "image/gif": ".gif"}
)

func (imageNode) Spec() NodeSpec {
	inBucket := show("store", "bucket")
	return NodeSpec{Type: "ai.image", Version: 1, Title: "Generate Image", Group: "ai", Mode: "perItem", PerItem: true, Icon: "image", Docs: "flow-nodes/generate-image.md",
		Description: "Makes pictures from a description with OpenAI, xAI, Gemini or a compatible server, and keeps them as files or in an S3 bucket.",
		Credentials: []CredentialSlot{
			{Name: "credential", Label: "Model Credential", Types: llm.ImageProviderNames(), Required: true},
			{Name: "storage", Label: "S3 bucket", Types: []string{"s3"}},
		},
		Parameters: []ParamSpec{
			{Name: "model", Label: "Model", Type: "string", Required: true, Default: "gpt-image-2.6-flare",
				Description: "The provider's image model: gpt-image-2.6-flare for OpenAI, grok-imagine-image-2.0 for xAI, or a Gemini image model."},
			{Name: "prompt", Label: "Prompt", Type: "markdown", Required: true, Default: "{{ $json.prompt }}"},
			{Name: "count", Label: "Pictures", Type: "number", Default: 1, Description: "1 to 10 for each item."},
			{Name: "size", Label: "Size", Type: "string", Placeholder: "1536x1024", Description: "OpenAI and compatible servers. Empty lets the model choose."},
			{Name: "quality", Label: "Quality", Type: "options", Options: imageQualities, Description: "OpenAI and compatible servers. Higher costs more."},
			{Name: "format", Label: "Format", Type: "options", Options: imageFormats, Description: "OpenAI and compatible servers. Empty is PNG."},
			{Name: "background", Label: "Background", Type: "options", Options: imageGrounds, Description: "OpenAI. Transparent needs PNG or WebP."},
			{Name: "aspect", Label: "Aspect ratio", Type: "string", Placeholder: "16:9", Description: "xAI and Gemini."},
			{Name: "resolution", Label: "Resolution", Type: "string", Placeholder: "2K", Description: "xAI and Gemini."},
			{Name: "store", Label: "Keep the pictures", Type: "options", Options: imageStores, Default: "run", Choices: []Choice{
				{Value: "run", Label: "As files of the run"}, {Value: "bucket", Label: "In an S3 bucket"}}},
			{Name: "folder", Label: "Folder", Type: "string", Default: defaultImages, ShowWhen: inBucket,
				Description: "Where in the bucket. Each picture gets a name of its own there."},
			{Name: "binaryProperty", Label: "Binary property", Type: "string", Default: "image", ShowWhen: show("store", "run"),
				Description: "The name each picture has under binary."},
		}}
}

func (imageNode) Ports(*Node) ([]string, []string) { return mainHandle, mainHandle }

func (imageNode) Check(n *Node, problem func(string, ...any)) {
	for _, k := range []string{"model", "prompt"} {
		if n.Parameters[k] != nil && strings.TrimSpace(paramString(n, k)) == "" {
			problem("give the %s", k)
		}
	}
	checkOption(n, "quality", imageQualities, problem)
	checkOption(n, "format", imageFormats, problem)
	checkOption(n, "background", imageGrounds, problem)
	checkOption(n, "store", imageStores, problem)
	if v, ok := n.Parameters["count"].(float64); ok && (v < 1 || v > maxImages) {
		problem("make 1 to %d pictures for each item", maxImages)
	}
	if optionOr(n, "store", "run") == "bucket" && credentialRef(n, "storage") == "" {
		problem("choose the S3 bucket")
	}
}

func (imageNode) Run(ctx context.Context, c *NodeCall) (_ [][]Item, err error) {
	tally := &aiTally{}
	var am *aiModel
	defer func() { c.auditAI(ctx, am, tally, err) }()
	var bucket *storageTarget
	stored := 0
	if optionOr(c.Node, "store", "run") == "bucket" {
		// The bucket is opened before anything is paid for.
		t, err := c.bucketOf(ctx, "storage")
		if err != nil {
			return nil, err
		}
		bucket = &t
		defer func() {
			c.r.changed(ctx, c, "storage.putObject", t.id, err, map[string]any{"source": "resource", "name": t.name, "bucket": t.client.Bucket, "objects": stored})
		}()
	}
	out := []Item{}
	for i, it := range c.input0() {
		p, err := c.ParamsFor(i)
		if err != nil {
			return nil, err
		}
		prompt := strings.TrimSpace(str(p["prompt"]))
		if p["prompt"] == nil {
			prompt = strings.TrimSpace(str(it.JSON["prompt"]))
		}
		if prompt == "" {
			return nil, errors.New("the prompt is empty for this item")
		}
		if am == nil {
			if am, err = c.imageModel(ctx, p); err != nil {
				return nil, err
			}
		}
		count := 1
		if v, ok := num(p["count"]); ok && v > 0 {
			count = min(int(v), maxImages)
		}
		req := llm.ImageRequest{Prompt: prompt, Count: count, Size: strings.TrimSpace(str(p["size"])), Aspect: strings.TrimSpace(str(p["aspect"])),
			Resolution: strings.TrimSpace(str(p["resolution"])), Quality: str(p["quality"]), Format: str(p["format"]), Background: str(p["background"])}
		made := 0
		for made < count {
			req.Count = count - made
			images, err := c.generateImages(ctx, am, req, tally)
			if err != nil {
				return nil, err
			}
			for _, img := range images {
				if made == count {
					break
				}
				made++
				j := maps.Clone(it.JSON)
				if j == nil {
					j = map[string]any{}
				}
				item := Item{JSON: j, Binary: maps.Clone(it.Binary), PairedItem: []Pair{{Item: i}}}
				name := fmt.Sprintf("image-%d-%d%s", c.itemIndex(i)+1, made, imageExtensions[img.MIME])
				info := map[string]any{"fileName": name, "contentType": img.MIME, "size": len(img.Data), "model": am.name, "prompt": prompt}
				if bucket != nil {
					folder := strings.Trim(strings.TrimSpace(str(p["folder"])), "/")
					if p["folder"] == nil {
						folder = "images/" + c.r.id
					}
					key := strings.TrimLeft(path.Join(folder, name), "/")
					if strings.Contains(key, "..") {
						return nil, errors.New("a folder has no .. in it")
					}
					if err := bucket.client.Put(ctx, key, bytes.NewReader(img.Data), int64(len(img.Data)), img.MIME); err != nil {
						return nil, scrubSecrets(err, bucket.client.SecretKey)
					}
					stored++
					info["key"], info["bucket"] = key, bucket.client.Bucket
				} else {
					ref, err := c.WriteFile(ctx, bytes.NewReader(img.Data), name, img.MIME)
					if err != nil {
						return nil, err
					}
					if item.Binary == nil {
						item.Binary = map[string]BinaryRef{}
					}
					item.Binary[orName(strings.TrimSpace(str(p["binaryProperty"])), "image")] = ref
				}
				j["image"] = info
				out = append(out, item)
			}
		}
	}
	return one(out), nil
}

// itemIndex is an item's place in the node's input: a node that runs once
// per item sees each as its first.
func (c *NodeCall) itemIndex(i int) int {
	if c.perItem {
		return c.Index
	}
	return i
}

// bucketOf opens the s3 resource of one of the node's slots, reached
// through the run's guarded dialer.
func (c *NodeCall) bucketOf(ctx context.Context, slot string) (storageTarget, error) {
	res, _, err := c.Resource(ctx, slot, "s3")
	if err != nil {
		return storageTarget{}, err
	}
	t := storageTarget{client: s3Client(res.Values), id: res.ID, name: res.Name, private: res.AdminSaved}
	c.bucketHTTP(ctx, t.client, t.private)
	return t, nil
}

func (c *NodeCall) bucketHTTP(ctx context.Context, client *s3.Client, private bool) {
	client.HTTP = c.r.m.integrationHTTP(5*time.Minute, c.r.egressDialer(ctx, endpointHost(client.Endpoint), private, 15*time.Second))
}

// imageModel is the node's image model, called as chat models are: its
// key added at egress, within the AI policy and the workspace's limits.
func (c *NodeCall) imageModel(ctx context.Context, p map[string]any) (*aiModel, error) {
	info, err := c.Credential(ctx, "credential")
	if err != nil {
		return nil, err
	}
	prov, ok := llm.ProviderOf(info.Type)
	if !ok {
		return nil, fmt.Errorf("the Credential %s is a %s, not a model provider's", info.Name, info.Type)
	}
	name := strings.TrimSpace(str(p["model"]))
	if p["model"] == nil {
		name = "gpt-image-2.6-flare"
	}
	return &aiModel{provider: prov.Name, name: name, api: prov.API, user: c.r.actor.ID, endpoint: endpointOf(prov, info.BaseURL), base: info.BaseURL}, nil
}

// generateImages makes one image request. A failed one is not sent
// again: it may have been billed.
func (c *NodeCall) generateImages(ctx context.Context, am *aiModel, req llm.ImageRequest, tally *aiTally) ([]llm.Image, error) {
	m := c.r.m
	ctx, cancel := context.WithTimeout(ctx, imageTimeout)
	defer cancel()
	callCtx, release, err := m.aiAllowed(ctx, am.user, am.provider, am.endpoint, am.name)
	if err != nil {
		return nil, err
	}
	defer release()
	if err := m.checkAILimit(ctx, c.r.p.WorkspaceID, am.provider); err != nil {
		return nil, err
	}
	prov, _ := llm.ProviderOf(am.provider)
	doer := llm.DoerFunc(func(r *http.Request) (*http.Response, error) { return c.modelHTTP(r.Context(), "credential", r) })
	images, usage, err := llm.GenerateImages(callCtx, prov, am.base, am.name, doer, req)
	if err != nil && usage.Total() == 0 {
		return nil, err
	}
	micros, priced := m.recordAIUsage(ctx, c.r.p.WorkspaceID, c.r.p.FlowID, am.provider, am.name, usage)
	if m.AIGate != nil {
		m.AIGate.Record(ctx, am.user, am.provider, am.name, usage, micros, priced)
	}
	tally.add(usage, micros, priced)
	return images, err
}
