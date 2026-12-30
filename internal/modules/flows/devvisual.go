package flows

import (
	"encoding/json"
	"fmt"
	"strings"
	"sync"

	"wemanageit/internal/appbuild"
)

// visualGuide tells the model how a drag-and-drop app is written, with the
// components there are.
var visualGuide = sync.OnceValue(func() string {
	var b strings.Builder
	b.WriteString(`

The draft is a drag-and-drop app. Its whole screen is page.json, its CSS is app.css; there is no index.html and no src/. The person also edits it by dragging, so keep the names of components and queries.
- page.json is {"version":1,"components":[…],"queries":[…],"state":{…},"theme":"light"|"dark"|"auto"}.
- A component is {"id","type","x","y","w","h","props":{…},"events":{…},"style":{…},"css","shown","parent","slot"}. The page is a grid of 12 columns with rows of 28 pixels and gaps of 12; x is 0 to 11, x+w at most 12. Components in one grid must not overlap. parent names the card, tabs, form or dialog it is in, whose inside is a 12-column grid of its own, and slot the tab, from 0. A dialog has no parent and opens with a step.
- id is a name for formulas: letters, digits and underscores, used once among components and queries. state, user, workspace, url, today, now, message and app are taken.
- A value in props, a query's args or a step is written as it is, or as {"expr":"<JavaScript expression>"}; text may hold {{expression}}. Expressions read component outputs (statusFilter.value, ordersTable.selected.id), queries (getOrders.result, .loading, .error), state.name, user.username, user.groups, workspace.name, url.query.name, today() and now(). shown is an expression without {"expr"}.
- A query is {"id","kind","target","args":{…},"onLoad":true,"onChange":true,"everySeconds":30,"success":[steps],"failure":[steps]}. kind is script or flow (target is its ID, from list_workspace), backend (target is backend/<target>.ts), table (target is a table its settings allow; args where, columns, orderBy, descending, limit) or code (JavaScript in "code" that runs in the page and may set state.name, await getOrders.run() and return a result). onLoad runs it when the page opens, onChange whenever its args change.
- events maps an event to steps, done in order: {"do":"run","query"}, {"do":"state","name","value"}, {"do":"message","text","tone":"good"|"neutral"|"bad"}, {"do":"open"|"close","dialog"}, {"do":"url","query":{…}}, {"do":"link","href"}, {"do":"code","code"}. A query's own success steps refresh the lists it changed.
- style takes background, color, borderColor, borderWidth, radius, padding, fontSize, fontWeight, align and shadow. css is CSS inside the component, where & is the component.
- A React component of the app's own is components/<Name>.tsx with a default export, used as type "custom:<Name>". It may export inputs ({title:"text"}), outputs (["value"]) and events (["change"]), and gets its props, set(output, value) and emit(event, detail).
- Give every input a label. build_preview shows the page to the person: build it after every change you want them to see.

Components (props; outputs; events):
`)
	var list struct {
		Components []struct {
			Type      string
			W, H      int
			Container bool
			Props     []struct{ Name, Kind string }
			Outputs   []string
			Events    [][]string
		}
	}
	_ = json.Unmarshal(appbuild.Components(), &list)
	for _, c := range list.Components {
		fmt.Fprintf(&b, "- %s", c.Type)
		if c.Container {
			b.WriteString(" (holds components)")
		}
		var props, events []string
		for _, p := range c.Props {
			props = append(props, p.Name+" "+p.Kind)
		}
		for _, e := range c.Events {
			if len(e) > 0 {
				events = append(events, e[0])
			}
		}
		fmt.Fprintf(&b, ", usually %dx%d: %s; %s; %s\n", c.W, c.H, strings.Join(props, ", "), strings.Join(c.Outputs, ", "), strings.Join(events, ", "))
	}
	b.WriteString("Kinds: data is a list of objects, columns a list of names, options a list of values or {value, label}, lines a list of texts, bool true or false.")
	return b.String()
})
