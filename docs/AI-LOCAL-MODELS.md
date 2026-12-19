# AI Local Models

**Artificial Intelligence → Local Models** keeps track of the model servers on your own network: Ollama, vLLM, LM Studio and llama.cpp's server. It shows whether each one answers and how fast, which models it has and which are loaded, how much GPU memory they use and how many tokens per second a model produces. For Ollama it also pulls and removes models, and it can deploy Ollama on one of your Servers.

Administrators add, change and remove model servers. Holders of Manage AI see the page and may run **Check Now**. The page is part of the main instance; it is not opened inside tenants.

Nothing on this page sends your data to a model. The checks read the server's model lists, and the speed test sends one fixed sentence.

## Model Servers

**Add Model Server** asks for:

| Field | What it is |
|---|---|
| Name | How the server is shown, up to 60 characters |
| Kind | Ollama, vLLM, LM Studio or llama.cpp |
| Address | The server's address on your network, such as `http://10.0.0.5:11434`. A trailing `/v1` is removed. |
| GPU Memory (MB) | The GPU memory the server has, for the GPU memory alert. Leave 0 when it has no GPU. Ollama does not report the total, so you enter it. |
| GPU Memory Alert (%) | When loaded models use this share of the GPU memory, an alert is raised: 50 to 100, 90 by default |
| Check it every minute | Off stops the checks and the alerts |

The address must be on a private network or loopback. Public, link-local and cloud metadata addresses are refused, as is a name that resolves to both private and public addresses, both when the server is saved and when it is checked, so the page cannot be used to reach other systems. An instance holds up to 20 model servers.

Changing a server's address or kind makes it another server: its models, loaded models, state, last speed test, waiting and running pulls are cleared, and its open alerts are resolved. The next check starts afresh.

### What Is Checked

Each enabled server is checked once a minute, four at a time, each with a 10 second limit:

| Kind | What WeManageIt reads |
|---|---|
| Ollama | `/api/version`, the models (`/api/tags`) and the loaded models with their GPU memory (`/api/ps`) |
| vLLM, LM Studio, llama.cpp | The models (`/v1/models`) |

The page shows whether the server answered, how long it took, its models, the loaded ones, the GPU memory they use and the last error. The error as the server wrote it is shown to administrators only; others see that the check failed. **Check Now** checks one server at once.

While the [kill switch](AI.md#kill-switch) is on, no server is checked and Check Now, the speed test, pulls and deployments are refused.

### Speed Test

**Test Speed** on a model asks it for a short answer to a fixed sentence and records the tokens per second: Ollama's own count and timing, or for the others the tokens the server reports over the time taken. It may take up to two minutes, so a model that takes long to load is still measured. Only administrators run it. Nothing from your instance is sent.

### Pulling and Removing Models

For Ollama, administrators can pull a model by its Ollama name, such as `llama3.1:8b`, and remove one. A pull runs in the background for up to two hours. The page shows the model being pulled, when it started, Ollama's progress and the last pull error, and **Cancel Pull** stops it at once. One pull runs per server at a time; a second is refused until the first ends. A pull that stops saying it is alive for two minutes (because the WeManageIt replica running it stopped) is cleared, and the next pull may start. Removing a model deletes it from the server.

Model servers have their own connection rules: the same private-network checks as above, and no time limit of their own beyond the check's 10 seconds, the speed test's two minutes and a pull's two hours.

vLLM, LM Studio and llama.cpp load the models they were started with, so their models are only listed.

### Use As Provider

**Use As Provider** points a provider at the server: the Ollama provider for an Ollama server, the OpenAI-compatible provider for the others. The provider's address becomes the server's `/v1` address and its allowed models become the server's models. The change goes through the provider policy like any other: it is recorded as `ai.policy.update`, and keys saved for the old address stop working. The **Provider** column shows which provider uses each server.

## Deploy Ollama

**Deploy Ollama** installs the [Ollama add-on](ADDONS.md) on one of your Servers and adds it here:

| Field | What it does |
|---|---|
| Server | The Server to run it on |
| Private Address | The address Ollama is published on, because its API has no authentication. On the Server WeManageIt runs on, `127.0.0.1` works. On any other Server it must be a private address WeManageIt knows that Server has: the address its agent connects from, or an interface address its agent reported (with host management on). The form lists them when one is wrong. Public and unspecified addresses (`0.0.0.0`) are refused. An IPv6 address is accepted. |
| Port | 1024 to 65535, 11434 by default |
| Use the Server's NVIDIA GPUs | Runs the container with the NVIDIA runtime and all GPUs. The form checks the Server's Docker for the `nvidia` runtime and turns this on when it is there. |
| GPU Memory (MB) | For the GPU memory alert |
| Memory Limit, CPU Limit | The container's limits, 16g and 4 CPUs by default |
| Keep Models Loaded For | 5 minutes, 1 hour or always |
| Models To Pull | Up to 5 models, pulled one after another once Ollama answers |

Before anything is installed, WeManageIt checks the name is free, the 20-server limit and the address. Deploying needs an administrator and a fresh sign-in check (step-up). It is recorded as `ai.models.deploy` and the add-on install as `addon.install`. The model server keeps the Server and the add-on installation it came from; removing the model server here leaves the add-on installed. If the model server cannot be added after the add-on is installed (another deployment took the name or the last place meanwhile), removal of the add-on is queued (it runs in the background, and Add-ons shows when it is gone), the deployment is recorded as a failed `ai.models.deploy` with the removal's job, and the message says so; if removing it fails too, the message names the installation to remove in Add-ons.

To use a GPU, the Server needs an NVIDIA driver and the NVIDIA Container Toolkit, with Docker's `nvidia` runtime configured.

## Alerts and Observe

| Alert | When |
|---|---|
| `ai_model_server_down` | A server that answered before stops answering. It resolves when it answers again. |
| `ai_model_gpu_memory` | Loaded models use the server's alert share of its GPU memory. It resolves when they use less. |

Both go through your [Alerters](ALERTS.md) like any other alert and open this page. An alert says only what happened, such as the status the server answered; what the server wrote stays on this page for administrators.

The servers' state is also kept as metrics, for Observe's Explore page, dashboards and alert rules:

| Metric | What it is |
|---|---|
| `wmi_ai_model_server_up` | 1 when the server answered its last check |
| `wmi_ai_model_server_latency_seconds` | How long the last check took |
| `wmi_ai_model_server_models` | Models on the server |
| `wmi_ai_model_server_loaded_models` | Models loaded now |
| `wmi_ai_model_server_gpu_memory_used_bytes` | GPU memory the loaded models use |
| `wmi_ai_model_server_gpu_memory_bytes` | The GPU memory entered for the server |
| `wmi_ai_model_server_tokens_per_second` | The last speed test's result |

Each carries `server` (the name) and `kind` labels; the speed test's metric also carries `model`. Servers that are turned off report nothing.

## Audit

Adding, changing and removing a server (`ai.models.server.add`, `ai.models.server.update`, `ai.models.server.remove`), speed tests (`ai.models.speed`), pulls (`ai.models.pull`), cancelled pulls (`ai.models.pull.cancel`), removed models (`ai.models.remove`) and deployments (`ai.models.deploy`) are recorded in the audit log.

## Command Line

`wmi ai models` lists the servers with their state, models, speed and provider. `wmi ai models check NAME` checks one now and exits 1 when it is down. See [CLI](CLI.md).

## API

| Method | Path | Who |
|---|---|---|
| GET | `/api/ai/model-servers` | Manage AI |
| POST | `/api/ai/model-servers` | Administrators |
| PUT, DELETE | `/api/ai/model-servers/{id}` | Administrators |
| POST | `/api/ai/model-servers/{id}/check` | Manage AI |
| POST | `/api/ai/model-servers/{id}/speed` | Administrators |
| POST | `/api/ai/model-servers/{id}/pull`, `/api/ai/model-servers/{id}/pull/cancel`, `/api/ai/model-servers/{id}/remove-model` | Administrators (Ollama only) |
| POST | `/api/ai/model-servers/deploy` | Administrators, with step-up |

## Not Included Yet

- The desktop client does not show this page yet.
- vLLM, LM Studio and llama.cpp do not report loaded models or GPU memory through their APIs, so those columns stay empty for them.
- Deploying vLLM, LM Studio or llama.cpp is not offered; add them by address.
