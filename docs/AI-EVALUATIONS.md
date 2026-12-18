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
| A run with no progress for 5 minutes | Marked as interrupted |

**Results** shows each case, the tools it tried and each check that passed or failed. Runs keep the checks and the tools, never the answer's text.

## In CI

`wmi ai evals run NAME` runs an evaluation as the key's person, waits for it (up to ten minutes) and prints each case. It exits 0 when every case passed and 1 when one failed or the run stopped, so a pipeline can stop on it. `wmi ai evals` lists them and `wmi ai evals runs NAME` shows recent runs. Use an AI key or API key of a person meant for this, with only the rights the cases need. See [CLI](CLI.md).

The API does the same: `POST /api/ai/evals/{id}/run?wait=1` answers 200 with the finished run, or 202 with the run still going.

## Audit

Creating, changing and removing an evaluation (`ai.eval.create`, `ai.eval.update`, `ai.eval.delete`) and each run (`ai.eval.run`) are recorded in the audit log. Each case's model call is recorded as `ai.call` with the feature `evaluation`.

## API

| Method | Path | Who |
|---|---|---|
| GET, POST | `/api/ai/evals` | Use AI with Manage AI or administrator |
| PUT, DELETE | `/api/ai/evals/{id}` | Same |
| POST | `/api/ai/evals/{id}/run` | Same; `?wait=1` waits for the run |
| GET | `/api/ai/evals/{id}/runs` | Same |
| GET | `/api/ai/eval-runs/{run}` | Same |

## Not Included Yet

- Evaluations do not run on a schedule; run them by hand or from CI.
- The desktop client does not show them yet.
