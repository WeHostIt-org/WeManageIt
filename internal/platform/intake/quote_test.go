package intake

import "testing"

func TestQuote(t *testing.T) {
	for in, want := range map[string]string{
		"[pay](https://evil.example.com/x) @everyone <!channel> *b*": " pay (https: //evil.example .com/x)  everyone  !channel   b ",
		"see www.evil.rs or evil.co.uk/login\nnow":                   "see www.evil .rs or evil.co .uk/login now",
		"evil.py/x": "evil .py/x",
		"TypeError: a.b.map is not a function in src/cart.ts, app.js:3": "TypeError: a.b.map is not a function in src/cart.ts, app.js:3",
		"Object.keys failed. It broke":                                  "Object.keys failed. It broke",
		"Order 1.4.0":                                                   "Order 1.4.0",
	} {
		if got := Quote(in); got != want {
			t.Errorf("%q\n got %q\nwant %q", in, got, want)
		}
	}
	if got := Plain("shop.example.com <b>"); got != "shop.example.com  b " {
		t.Error(got)
	}
}
