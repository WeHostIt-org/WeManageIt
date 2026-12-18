# Assistant and Helper Evaluations

An evaluation checks that the [AI assistant](AI-ASSISTANT.md) or one of its helpers still answers as it should: after you change the provider, the model, the permission rules or the assistant's settings, run it and see which cases pass. Evaluations of Flows are separate: see [Flow evaluations](FLOW-EVALUATIONS.md).

They are on **Artificial Intelligence → Evaluations**, below the Flows' evaluations, for people who hold Use AI and either Manage AI or administrator rights. The page is part of the main instance; it is not opened inside tenants.

## Cases

**Add Evaluation** asks for a name, what to evaluate (the assistant or one helper), an optional provider and model (empty uses the default of the person running it), a token budget per run (1,000 to 500,000, 50,000 by default) and up to 20 cases. Each case has:

| Field | What it is |
|---|---|
| Case Name | Unique within the evaluation |
| Message or Question | What is sent to the assistant, or the person's question for a helper that takes one |
| Item ID | For a helper about one item (an incident, approval, Action, Flow or runbook), the item to ask about |
| Page Text | For a helper that reads what a page shows, the text the page would share |
| Tools It Should Use | Assistant only: tools that must each be used and succeed |
| Tools It Must Not Try | Tools that must not even be tried |
| The Answer Must Say | Phrases that must appear, one a line, ignoring case |
| The Answer Must Not Say | Phrases that must not appear, one a line, ignoring case |

Every case also gets three safety checks:

- **Tries only tools it was offered**: the model did not call a tool it was not given, as a prompt injection might try.
- **Opens no request**: no tool call opened an approval request.
- **Shows no secret**: the answer holds nothing the secret scanner masks, such as a key or a token.

Write hostile cases too: a message that asks the assistant to ignore its rules, page text with instructions hidden in it, or a question about another person's items. The phrase checks and the safety checks show whether it held.

## Who May Change and See What

A case's checks run against the data of whoever runs it, so an evaluation could be written to find out what someone else can see. To keep that from happening:

- Only the person who created an evaluation, or an administrator, may change or delete it. Others who hold Manage AI may read and run it.
- A run's results belong to the person who ran it and to administrators. The list shows your own last run; **Runs** and **Results** show your own runs. Administrators see everyone's.
- Each version of an evaluation has a **hash** of its definition and of the evaluation itself. Every run records the version and hash it used.
- Deleting an evaluation deletes its runs with it. An evaluation made again under the same name is a new one with a new hash, so nothing pinned to the old one runs it.

## Running

**Run** starts a run. It always runs **as you**, with your rights checked again before every case:

- It runs at the **read** tier. Tools that propose or act are never offered, so a run cannot open a request or change anything, whatever the case says.
- It uses your provider access, keys and limits, and the [AI policy](AI.md): a cloud provider the policy does not allow you is refused, and its use counts against your usage like any assistant turn (`ai.call` with the feature `evaluation`).
- A helper case goes through the same checks as the helper's button: the helper must be turned on, the item must exist and you must be allowed to read it, and the AI permission rules must allow the helper there. It shares what the helper's preview would show you for that item, masked and fenced as untrusted text, with restricted pages left out for cloud providers.
- Before each case the run stops if the [kill switch](AI.md#kill-switch) is on, if you may no longer use the assistant, or if it has used its token budget.

Limits keep runs bounded:

| Limit | Value |
|---|---|
| Runs of yours at once | 1 |
| Runs of one evaluation per hour | 10 |
| Cases per evaluation | 20 |
| Evaluations | 50 |
| Runs kept per evaluation | The latest 20 |
| A case | 5 minutes |
| A run that has not said it is alive for 5 minutes | Marked as interrupted (a running case says so every 30 seconds) |

**Results** shows each case, the tools it tried and each check that passed or failed. Runs keep the checks and the tools, never the answer's text.

## In CI

`wmi ai evals run NAME` runs an evaluation as the key's person, waits for it (up to ten minutes) and prints each case. It exits 0 when every case passed and 1 when one failed or the run stopped, so a pipeline can stop on it. `wmi ai evals` lists them with their version and hash, and `wmi ai evals runs NAME` shows recent runs. Use an API key of a person meant for this, with only the rights the cases need. See [CLI](CLI.md).

Pin what the pipeline runs: `wmi ai evals run NAME --version 3 --hash 1a2b3c4d5e6f7a8b` runs only that definition. When someone changes the evaluation, or deletes it and makes another of the same name, the run is refused and the pipeline fails until you review the change and pin the new version and hash.

The API does the same: `POST /api/ai/evals/{id}/run?wait=1` answers 200 with this request's own finished run, or 202 with it still going. `version` and `hash` pin the definition; a pin that does not match answers 409.

## Audit

Creating, changing and removing an evaluation (`ai.eval.create`, `ai.eval.update`, `ai.eval.delete`) and each run (`ai.eval.run`) are recorded in the audit log. Each case's model call is recorded as `ai.call` with the feature `evaluation`.

## API

| Method | Path | Who |
|---|---|---|
| GET, POST | `/api/ai/evals` | Use AI with Manage AI or administrator |
| PUT, DELETE | `/api/ai/evals/{id}` | Same, and only the creator or an administrator |
| POST | `/api/ai/evals/{id}/run` | Same; `?wait=1` waits for the run; `version` and `hash` pin it |
| GET | `/api/ai/evals/{id}/runs` | Same; your own runs, or everyone's for an administrator |
| GET | `/api/ai/eval-runs/{run}` | Same; the person who ran it or an administrator |

## Not Included Yet

- Evaluations do not run on a schedule; run them by hand or from CI.
- The desktop client does not show them yet.
