package websites

import (
	"encoding/json"
	"errors"
	"testing"
)

const games = `{
    "games": [
        {
            "id": "minecraft-java",
            "name": "Minecraft",
            "price": 5.990,
            "tags": ["sandbox", "survival"]
        },
        {
            "id": "ark-evolved",
            "name": "ARK: Survival Evolved",
            "homePrice": 17.99
        }
    ],
    "updated": "2026-10-01"
}
`

func TestApplyKeepsFormatting(t *testing.T) {
	for _, c := range []struct {
		name string
		src  string
		op   Operation
		want string
	}{
		{"set a string", games, Operation{Op: "set", Pointer: "/games/1/name", Value: json.RawMessage(`"ARK <Evolved> & more"`), Base: json.RawMessage(`"ARK: Survival Evolved"`)}, `{
    "games": [
        {
            "id": "minecraft-java",
            "name": "Minecraft",
            "price": 5.990,
            "tags": ["sandbox", "survival"]
        },
        {
            "id": "ark-evolved",
            "name": "ARK <Evolved> & more",
            "homePrice": 17.99
        }
    ],
    "updated": "2026-10-01"
}
`},
		{"remove the last field", games, Operation{Op: "remove", Pointer: "/games/1/homePrice", Base: json.RawMessage(`17.99`)}, `{
    "games": [
        {
            "id": "minecraft-java",
            "name": "Minecraft",
            "price": 5.990,
            "tags": ["sandbox", "survival"]
        },
        {
            "id": "ark-evolved",
            "name": "ARK: Survival Evolved"
        }
    ],
    "updated": "2026-10-01"
}
`},
		{"remove a middle field", games, Operation{Op: "remove", Pointer: "/games/0/name"}, `{
    "games": [
        {
            "id": "minecraft-java",
            "price": 5.990,
            "tags": ["sandbox", "survival"]
        },
        {
            "id": "ark-evolved",
            "name": "ARK: Survival Evolved",
            "homePrice": 17.99
        }
    ],
    "updated": "2026-10-01"
}
`},
		{"add a field", games, Operation{Op: "set", Pointer: "/games/1/tier", Value: json.RawMessage(`"heavy"`)}, `{
    "games": [
        {
            "id": "minecraft-java",
            "name": "Minecraft",
            "price": 5.990,
            "tags": ["sandbox", "survival"]
        },
        {
            "id": "ark-evolved",
            "name": "ARK: Survival Evolved",
            "homePrice": 17.99,
            "tier": "heavy"
        }
    ],
    "updated": "2026-10-01"
}
`},
		{"append a record", games, Operation{Op: "insert", Pointer: "/games/-", Value: json.RawMessage(`{"id":"valheim","name":"Valheim"}`)}, `{
    "games": [
        {
            "id": "minecraft-java",
            "name": "Minecraft",
            "price": 5.990,
            "tags": ["sandbox", "survival"]
        },
        {
            "id": "ark-evolved",
            "name": "ARK: Survival Evolved",
            "homePrice": 17.99
        },
        {
            "id": "valheim",
            "name": "Valheim"
        }
    ],
    "updated": "2026-10-01"
}
`},
		{"insert a record first", games, Operation{Op: "insert", Pointer: "/games/0", Value: json.RawMessage(`{"id":"dayz"}`)}, `{
    "games": [
        {
            "id": "dayz"
        },
        {
            "id": "minecraft-java",
            "name": "Minecraft",
            "price": 5.990,
            "tags": ["sandbox", "survival"]
        },
        {
            "id": "ark-evolved",
            "name": "ARK: Survival Evolved",
            "homePrice": 17.99
        }
    ],
    "updated": "2026-10-01"
}
`},
		{"remove the first record", games, Operation{Op: "remove", Pointer: "/games/0"}, `{
    "games": [
        {
            "id": "ark-evolved",
            "name": "ARK: Survival Evolved",
            "homePrice": 17.99
        }
    ],
    "updated": "2026-10-01"
}
`},
		{"inline list item", games, Operation{Op: "set", Pointer: "/games/0/tags/1", Value: json.RawMessage(`"building"`)}, `{
    "games": [
        {
            "id": "minecraft-java",
            "name": "Minecraft",
            "price": 5.990,
            "tags": ["sandbox", "building"]
        },
        {
            "id": "ark-evolved",
            "name": "ARK: Survival Evolved",
            "homePrice": 17.99
        }
    ],
    "updated": "2026-10-01"
}
`},
		{"compact file stays compact", `{"a":[1,2],"b":{"c":true}}`, Operation{Op: "insert", Pointer: "/a/-", Value: json.RawMessage(`{"x": 1}`)}, `{"a":[1,2, {"x":1}],"b":{"c":true}}`},
		{"empty list", "{\n  \"items\": []\n}\n", Operation{Op: "insert", Pointer: "/items/0", Value: json.RawMessage(`{"a":1}`)}, "{\n  \"items\": [\n    {\n      \"a\": 1\n    }\n  ]\n}\n"},
		{"emptied list", "{\n  \"items\": [\n    1\n  ]\n}\n", Operation{Op: "remove", Pointer: "/items/0"}, "{\n  \"items\": []\n}\n"},
		{"escaped key", `{"a/b": {"~x": 1}}`, Operation{Op: "set", Pointer: "/a~1b/~0x", Value: json.RawMessage(`2`)}, `{"a/b": {"~x": 2}}`},
	} {
		t.Run(c.name, func(t *testing.T) {
			got, err := Apply([]byte(c.src), c.op)
			if err != nil {
				t.Fatal(err)
			}
			if string(got) != c.want {
				t.Fatalf("got\n%s\nwant\n%s", got, c.want)
			}
			var v any
			if err := json.Unmarshal(got, &v); err != nil {
				t.Fatalf("result is not JSON: %v", err)
			}
		})
	}
}

func TestApplyRefusesConflictsAndBadInput(t *testing.T) {
	if _, err := Apply([]byte(games), Operation{Op: "set", Pointer: "/games/1/name", Value: json.RawMessage(`"x"`), Base: json.RawMessage(`"ARK"`)}); !errors.Is(err, ErrConflict) {
		t.Fatalf("stale base: %v", err)
	}
	// Equal JSON in another spelling is not a conflict.
	if _, err := Apply([]byte(games), Operation{Op: "set", Pointer: "/games/0/price", Value: json.RawMessage(`6`), Base: json.RawMessage(`5.99`)}); err != nil {
		t.Fatal(err)
	}
	if _, err := Apply([]byte(games), Operation{Op: "set", Pointer: "/games/1/tier", Value: json.RawMessage(`"x"`), Base: json.RawMessage(`"light"`)}); !errors.Is(err, ErrConflict) {
		t.Fatalf("field added upstream: %v", err)
	}
	for _, op := range []Operation{
		{Op: "set", Pointer: "/games/7/name", Value: json.RawMessage(`"x"`)},
		{Op: "set", Pointer: "/missing/name", Value: json.RawMessage(`"x"`)},
		{Op: "set", Pointer: "/games/01/name", Value: json.RawMessage(`"x"`)},
		{Op: "set", Pointer: "games", Value: json.RawMessage(`"x"`)},
		{Op: "set", Pointer: "/games/0/name", Value: json.RawMessage(`not json`)},
		{Op: "insert", Pointer: "/updated/0", Value: json.RawMessage(`1`)},
		{Op: "remove", Pointer: "/games/2"},
		{Op: "move", Pointer: "/games/0"},
	} {
		if _, err := Apply([]byte(games), op); err == nil {
			t.Errorf("%+v applied", op)
		}
	}
	if _, err := Apply([]byte(`{"a": 1,}`), Operation{Op: "set", Pointer: "/a", Value: json.RawMessage(`2`)}); err == nil {
		t.Error("invalid document accepted")
	}
}
