package cloud

import "testing"

func TestGuessInvoiceColumns(t *testing.T) {
	for _, c := range []struct {
		header       []string
		amount, item string
	}{
		{[]string{"product", "description", "resource_id", "total_net"}, "total_net", "resource_id"},
		{[]string{"Resource-UUID", "USD", "Total"}, "Total", "Resource-UUID"},
		{[]string{"when", "who"}, "", ""},
	} {
		got := guessColumns(c.header)
		if got["amount"] != c.amount || got["externalId"] != c.item {
			t.Errorf("%v: %v", c.header, got)
		}
	}
}
