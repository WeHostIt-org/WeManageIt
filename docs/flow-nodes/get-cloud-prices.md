# Get Cloud Prices

Get Cloud Prices lists the sizes your provider connections offer with their price, cheapest first. Use it to choose a size, or to compare providers, before [Create Cloud Server](create-cloud-server.md). It only reads what Cloud already read from the providers, and asks for no Approval.

## Parameters

| Parameter | What It Does | Default |
|---|---|---|
| Connection (`connection`) | By name or ID; empty looks at every connection. | none |
| Location (`location`) | Such as `nbg1`; empty lists every location. | none |
| Least vCPUs (`minVcpus`), Least Memory (GB) (`minMemoryGb`) | Leaves smaller sizes out. | `0` |
| Only Sizes the Rails Allow (`onlyAllowed`) | Leaves out what the connection could not create. | on |
| At Most (`limit`) | How many to list, 1 to 500. | `10` |

## Input and Output

- **Inputs:** `main`.
- **Outputs:** `main`: one item per size and location:

```json
{"connection": "Main", "type": "cx22", "name": "CX22", "location": "nbg1", "vcpus": 2, "memoryMb": 4096, "diskGb": 40, "monthly": "3.79", "currency": "EUR", "allowed": true}
```

## Limits and Errors

- Prices are the provider's list prices a month, before tax. Prices in different currencies are never compared: they are listed currency by currency.
- Sizes the provider is retiring, and sizes with no known price, are left out.

---

[Flow Nodes](README.md) · [WeManageIt Nodes](../FLOWS-WMI-NODES.md) · [Cloud](../CLOUD.md)
