# XML

XML turns XML text in a field into JSON, or an item's JSON into XML text. Use it for SOAP services and older appliance APIs that speak XML: call them with [HTTP Request](http-request.md), then read the reply here, or build the request body here first.

It reads XML the way n8n's XML node does (the xml2js layout), so imported workflows keep their shapes.

## Parameters

| Parameter | What It Does | Default |
|---|---|---|
| Mode (`mode`) | `toJson` (XML to JSON) or `toXml` (JSON to XML). | `toJson` |
| XML field (`field`) | With `toJson`: the field that holds the XML; a dotted path reads a nested field. | `data` |
| Put the JSON in (`outputField`) | With `toJson`: empty makes the parsed JSON the whole item, as n8n does. A name puts it in that field and keeps the item's other fields. | empty |
| Always use lists (`explicitArray`) | With `toJson`: put every child element in a list, even when there is one. | off |
| Keep the root element (`explicitRoot`) | With `toJson`: the JSON starts with the root element's name. | on |
| Merge attributes (`mergeAttrs`) | With `toJson`: put attributes beside child elements instead of under the attributes key. | off |
| Ignore attributes (`ignoreAttrs`) | With `toJson`: leave attributes out. | off |
| Trim text (`trim`) | With `toJson`: trim spaces around text. | on |
| JSON field (`sourceField`) | With `toXml`: the field to turn into XML. Empty uses the whole item. | empty |
| Root element (`rootName`) | With `toXml`: the root element, used unless the JSON is one object of one key (which becomes the root). | `root` |
| Leave out the XML declaration (`headless`) | With `toXml`: no `<?xml version="1.0" encoding="UTF-8"?>` line. | off |
| Indent (`pretty`) | With `toXml`: indent elements by two spaces. | on |
| Put the XML in (`xmlField`) | With `toXml`: the field for the XML text. | `data` |
| Attributes key (`attrKey`) | The key that holds an element's attributes. | `$` |
| Text key (`charKey`) | The key that holds an element's text when it also has attributes or children. | `_` |

## How XML Reads as JSON

- An element with only text becomes its text: `<total>2</total>` is `"total": "2"`. Values stay text; convert numbers in a later node.
- Attributes go under `$`: `<host id="1">web-1</host>` is `{"$": {"id": "1"}, "_": "web-1"}`.
- Repeated elements become a list; a single one stays a value unless **Always use lists** is on.
- Prefixes stay in names, as `soap:Envelope`, and namespace declarations are kept as attributes such as `xmlns:soap`.
- Comments and processing instructions are left out.

Building XML works the other way: keys become elements, `$` attributes and `_` text, and lists repeat their element. Keys are written in alphabetical order, and text is escaped. A key that is not an XML name, such as `bad name`, fails the node.

## Input and Output

- **Inputs:** `main`.
- **Outputs:** `main`: one item per input item, paired with it.

## Example

The field `body` holds:

```xml
<soap:Envelope xmlns:soap="http://schemas.xmlsoap.org/soap/envelope/">
  <soap:Body><GetHostsResponse><host id="1">web-1</host><host id="2">db-1</host></GetHostsResponse></soap:Body>
</soap:Envelope>
```

With **XML field** `body`, the item becomes:

```json
{"soap:Envelope": {"$": {"xmlns:soap": "http://schemas.xmlsoap.org/soap/envelope/"},
  "soap:Body": {"GetHostsResponse": {"host": [{"$": {"id": "1"}, "_": "web-1"}, {"$": {"id": "2"}, "_": "db-1"}]}}}}
```

A [Split Out](split-out.md) on `soap:Envelope.soap:Body.GetHostsResponse.host` then gives one item per host.

## Security, Limits and Errors

- **No entities and no DTDs.** A document with an `<!ENTITY>` declaration or a DOCTYPE internal subset is refused, so XML external entity (XXE) attacks and entity expansion ("billion laughs") cannot happen. Only XML's five predefined entities (such as `&amp;`) and character references are read; any other entity fails the node. Nothing is ever fetched.
- The XML must be well formed, with one root element, in UTF-8, US-ASCII or ISO-8859-1.
- At most 8 MiB of XML, 256 levels deep and 200,000 elements per item.
- Each output item is at most 1 MiB, and a node outputs at most 10,000 items; larger results fail the node.

---

[Flow Nodes](README.md) · [Flows](../FLOWS.md)
