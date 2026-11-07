package flows

import (
	"encoding/json"
	"strings"
)

// n8n's XML, HTML, HTML Extract, Markdown, JWT, TOTP and Compare Datasets
// nodes import as the nodes of the same names here (docs/FLOW-TEMPLATES.md,
// Importing From n8n).

func init() {
	for exported, imp := range map[string]n8nImporter{
		"xml":             {"core.xml", importXML},
		"html":            {"core.html", importHTML},
		"htmlExtract":     {"core.html", importHTMLExtract},
		"markdown":        {"core.markdown", importMarkdown},
		"jwt":             {"core.jwt", importJWT},
		"totp":            {"core.totp", importTOTP},
		"compareDatasets": {"core.compare", importCompare},
	} {
		RegisterN8nImport(exported, imp.typ, checked(imp.convert))
	}
}

func importXML(c *N8nNode) map[string]any {
	o := c.Object("options")
	opt := func(k string, def any) any {
		if v, ok := o[k]; ok {
			return n8nValue(v)
		}
		return def
	}
	field := c.String("dataPropertyName", "data")
	if c.String("mode", "xmlToJson") == "jsonToxml" {
		p := map[string]any{"mode": "toXml", "xmlField": field, "rootName": opt("rootName", "root"), "headless": opt("headless", false),
			"attrKey": opt("attrkey", "$"), "charKey": opt("charkey", "_"), "pretty": true}
		if _, ok := o["cdata"]; ok {
			c.Note("CDATA sections are written as escaped text.")
		}
		return p
	}
	if _, ok := o["normalizeTags"]; ok {
		c.Note("Tag names keep their case; lower-case them in a later node if needed.")
	}
	// n8n's defaults: merged attributes and untrimmed text.
	return map[string]any{"mode": "toJson", "field": field, "explicitArray": opt("explicitArray", false), "explicitRoot": opt("explicitRoot", true),
		"mergeAttrs": opt("mergeAttrs", true), "ignoreAttrs": opt("ignoreAttrs", false), "trim": opt("trim", false),
		"attrKey": opt("attrkey", "$"), "charKey": opt("charkey", "_")}
}

func importHTML(c *N8nNode) map[string]any {
	switch c.String("operation", "generateHtmlTemplate") {
	case "extractHtmlContent":
		return importHTMLExtract(c)
	case "convertToHtmlTable":
		c.Note("The table has no styling options here; style it where it is sent.")
		return map[string]any{"operation": "toTable", "tableField": "table"}
	}
	c.Unconverted("Generate HTML Template has no equivalent; build the HTML with an expression in Edit Fields.")
	return map[string]any{}
}

func importHTMLExtract(c *N8nNode) map[string]any {
	p := map[string]any{"operation": "extract", "source": c.String("sourceData", "json"), "field": c.String("dataPropertyName", "data"), "keepFields": false}
	o := c.Object("options")
	if v, ok := o["trimValues"].(bool); ok {
		p["trim"] = v
	} else {
		p["trim"] = true
	}
	rows := []any{}
	for _, v := range c.List("extractionValues.values") {
		ret := str(n8nValue(v["returnValue"]))
		if ret == "" {
			ret = "text"
		}
		rows = append(rows, map[string]any{"key": n8nValue(v["key"]), "selector": n8nValue(v["cssSelector"]), "return": ret,
			"attribute": n8nValue(v["attribute"]), "all": v["returnArray"] == true})
		if s, _ := v["skipSelectors"].(string); s != "" {
			c.Note("Skip selectors (%s) are not applied when extracting; narrow the CSS selector instead.", s)
		}
	}
	p["extractions"] = rows
	return p
}

func importMarkdown(c *N8nNode) map[string]any {
	if c.String("mode", "htmlToMarkdown") == "markdownToHtml" {
		return map[string]any{"mode": "toHtml", "text": c.Param("markdown"), "outputField": c.String("destinationKey", "data"),
			"allowHtml": true}
	}
	return map[string]any{"mode": "toMarkdown", "text": c.Param("html"), "outputField": c.String("destinationKey", "data")}
}

func importJWT(c *N8nNode) map[string]any {
	op := c.String("operation", "sign")
	if op != "decode" {
		c.Note("Choose a JWT Key Credential: n8n's JWT credential cannot be carried over.")
	}
	o := c.Object("options")
	switch op {
	case "verify":
		p := map[string]any{"operation": "verify", "token": c.Param("token"), "onInvalid": "error", "outputField": "payload"}
		if v, ok := n8nValue(o["clockTolerance"]).(float64); ok {
			p["leeway"] = v
		}
		if o["ignoreExpiration"] == true {
			c.Note("Ignore expiration has no equivalent; expired tokens fail verification here.")
		}
		if o["complete"] == true {
			p["includeHeader"] = true
		}
		return p
	case "decode":
		return map[string]any{"operation": "decode", "token": c.Param("token"), "outputField": "payload", "includeHeader": o["complete"] == true}
	}
	p := map[string]any{"operation": "sign", "issuedAt": true, "expiresIn": 0.0}
	claims := map[string]any{}
	if c.Bool("useJson", false) {
		switch v := c.Param("claimsJson").(type) {
		case string:
			if json.Unmarshal([]byte(v), &claims) != nil {
				p["claims"] = v
				c.Note("The claims are an expression; check it gives an object.")
				return p
			}
		case map[string]any:
			claims = v
		}
	} else {
		for k, v := range c.Object("claims") {
			claims[k] = n8nValue(v)
		}
	}
	for from, to := range map[string]string{"issuer": "issuer", "iss": "issuer", "subject": "subject", "sub": "subject", "audience": "audience", "aud": "audience"} {
		if v, ok := claims[from]; ok {
			p[to] = v
			delete(claims, from)
		}
	}
	if v, ok := claims["expiresIn"]; ok {
		p["expiresIn"] = v
		delete(claims, "expiresIn")
	}
	if _, ok := claims["jwtid"]; ok {
		p["jwtId"] = true
		delete(claims, "jwtid")
		c.Note("The token ID is a new random one each time.")
	}
	if len(claims) > 0 {
		p["claims"] = claims
	}
	return p
}

func importTOTP(c *N8nNode) map[string]any {
	c.Note("Choose a TOTP Secret Credential: n8n's TOTP credential cannot be carried over.")
	return map[string]any{"operation": "generate", "outputField": "totp"}
}

func importCompare(c *N8nNode) map[string]any {
	rows := []any{}
	for _, v := range c.List("mergeByFields.values") {
		rows = append(rows, map[string]any{"fieldA": n8nValue(v["field1"]), "fieldB": n8nValue(v["field2"])})
	}
	resolve := map[string]string{"preferInput1": "a", "preferInput2": "b", "mix": "mix", "includeBoth": "both"}[c.String("resolve", "preferInput2")]
	if resolve == "" {
		resolve = "both"
	}
	if resolve == "mix" {
		c.Note("Mix takes A's version with B's values for every field that differs; n8n let you pick the fields.")
	}
	o := c.Object("options")
	p := map[string]any{"fields": rows, "resolve": resolve, "looseTypes": o["fuzzyCompare"] == true}
	if s := str(n8nValue(o["skipFields"])); strings.TrimSpace(s) != "" {
		skip := []any{}
		for _, f := range fieldNames(s) {
			skip = append(skip, f)
		}
		p["skipFields"] = skip
	}
	return p
}
