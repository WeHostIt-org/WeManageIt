# No Operation

No Operation passes its items on unchanged. Use it as a named point in the graph: where branches meet before the next step, a placeholder while you build, or a node to pin test data on.

## Parameters

This node has no parameters.

## Input and Output

- **Inputs:** `main`.
- **Outputs:** `main`: the same items, in the same order.

## Example

Two branches of an [If](if.md) both connect to a No Operation node called "Done". With one item on each branch, "Done" runs once, after both, and outputs both items.

---

[Flow Nodes](README.md) · [Flows](../FLOWS.md)
