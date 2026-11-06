# Loop Over Items

Loop Over Items splits its items into batches and runs the nodes on its Loop output once per batch. The last of those nodes connects back to the loop's Back input. When every batch is done, everything that came back goes out on its Done output. Use it to call an API a few items at a time, to wait between batches, or to handle each item fully before the next.

Most nodes already work on every item, so a loop is only needed when batches must run one after another.

## Parameters

| Parameter | What It Does | Default |
|---|---|---|
| Batch size (`batchSize`) | Required. Items per pass, 1 to 10,000. It can be an expression. | `1` |

## Input and Output

- **Inputs:** `main`, the items to loop over, and `back`, shown as Back, what each pass returns.
- **Outputs:** `loop`, the current batch, and `done`, everything that came back, once every batch has passed.

The loop's body is every node its Loop output reaches before coming back to it. A pass ends when every body node has finished; the loop then sends the next batch, or sends what came back on Done. In the body, `$input.all()` is the current batch.

Each pass of a body node is its own record in the run (run index 0, 1, 2…), so you can see every pass.

**Pairing.** When a pass returns as many items as its batch had, each returned item pairs with the batch item in the same place. Otherwise every returned item pairs with every item of its batch. Done's items pair with the loop's input items.

Loops can be nested: an inner loop's Done can connect to the outer loop's Back. A run that waits in a loop, for a [Wait](wait.md) or a [Wait for Approval](approval.md), carries on with the same pass when it resumes.

## Example

Start → Split Out (field `n`) → Loop Over Items (batch size 2); the Loop output goes to Edit Fields, which sets `twice` to `{{ $json.value * 2 }}` and connects back to Back; Done goes to Aggregate on the field `twice`.

Run with `{"n": [1, 2, 3, 4, 5]}`:

- passes: items 1–2, 3–4, then 5 (three passes of Edit Fields);
- Aggregate's item: `{"twice": [2, 4, 6, 8, 10]}`.

## Limits and Errors

- The Back input must be connected from a node inside the loop, after its Loop output.
- A node cannot be both inside the loop and after its Done output.
- Connections back to an earlier node are allowed only into a loop's Back input; any other cycle does not save.
- A loop runs at most 10,000 passes, and gathers at most 10,000 items on Done.
- With no input items, the loop and everything after it, Done included, are skipped.

---

[Flow Nodes](README.md) · [Flows](../FLOWS.md)
