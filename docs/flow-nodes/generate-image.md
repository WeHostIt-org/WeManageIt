# Generate Image

Generate Image makes pictures from a description, with a model provider's Credential, and keeps them as files of the run or in an S3 bucket. As a tool of an [AI Agent](ai-agent.md), it lets the agent make pictures.

## Parameters

| Parameter | What It Does | Default |
|---|---|---|
| Model Credential (`credential`) | Required. An OpenAI, xAI Grok, Google Gemini or OpenAI-compatible Credential. | none |
| Model (`model`) | Required. The provider's image model, such as `gpt-image-2.6-flare` for OpenAI, `grok-imagine-image-2.0` for xAI, or a Gemini image model. | `gpt-image-2.6-flare` |
| Prompt (`prompt`) | Required. What the picture shows. | `{{ $json.prompt }}` |
| Pictures (`count`) | How many for each item, 1 to 10. | 1 |
| Size (`size`) | OpenAI and compatible servers: such as `1536x1024`. | the model's choice |
| Quality (`quality`) | OpenAI and compatible servers: `low`, `medium` or `high`. Higher costs more. | the model's choice |
| Format (`format`) | OpenAI and compatible servers: `png`, `jpeg` or `webp`. | `png` |
| Background (`background`) | OpenAI: `opaque` or `transparent`, which needs PNG or WebP. | the model's choice |
| Aspect ratio (`aspect`) | xAI and Gemini: such as `16:9`. | the model's choice |
| Resolution (`resolution`) | xAI and Gemini: such as `2K`. | the model's choice |
| Keep the pictures (`store`) | `run`: as files of the run, in the [binary data store](../FLOWS.md#binary-data). `bucket`: in an S3 bucket. | `run` |
| S3 bucket (`storage`) | With `bucket`: the S3 resource to write to. | none |
| Folder (`folder`) | With `bucket`: where in it. | `images/` and the run's ID |
| Binary property (`binaryProperty`) | With `run`: the name each picture has under `binary`. | `image` |

A setting the provider does not take fails the node with a message that says so, rather than being dropped.

## Input and Output

- **Inputs:** `main`. Pictures are made for each item.
- **Outputs:** `main`, one item per picture: the input item, with `image` added:

```json
{
  "prompt": "a tabby cat on a server rack",
  "image": {"fileName": "image-1-1.png", "contentType": "image/png", "size": 1048576, "model": "gpt-image-2.6-flare", "prompt": "a tabby cat on a server rack"}
}
```

With `bucket`, `image` also has `bucket` and `key`, the picture's place there, and the item has no file.

## Cost and Limits

Each request follows the [AI policy](../AI.md#flows) and counts against the workspace's [AI usage limits](../FLOWS-AI.md#usage-limits). OpenAI and Gemini count tokens, so the cost shows once the model has a [price](../FLOWS-AI.md#prices); xAI bills by the picture and counts none, so its cost is left out. A request that fails is not sent again on its own, since the provider may have billed it.

An [evaluation](../FLOW-EVALUATIONS.md) makes pictures as files, but writes none to a bucket unless it allows the node.

[Flow Nodes](README.md)
