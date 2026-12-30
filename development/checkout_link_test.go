package development

import (
	"net/url"
	"testing"
)

func TestCheckoutEntryScopedToInvocation(t *testing.T) {
	w := wire{console: "/admin/system/connectors", key: "cashier", source: "first"}
	const target = "http://127.0.0.1:8080/?record=rec_2"
	first := w.checkoutURL("cs_test_same", target)
	u, err := url.Parse(first)
	if err != nil || u.Query().Get("return_to") != "/?record=rec_2" || u.Query().Get("checkout") != "cs_test_same" || u.Query().Get("development") != "cashier" {
		t.Fatal(first)
	}
	w.source = "second"
	if first == w.checkoutURL("cs_test_same", target) {
		t.Fatal("reused first app's checkout link")
	}
	for _, v := range []string{"https://outside.invalid/path", "//outside.invalid", "http://localhost/%2fexample.org", "http://localhost/%5Cexample.org", "http://localhost/admin", "http://localhost@outside.invalid/"} {
		link, _ := url.Parse(w.checkoutURL("cs_test_same", v))
		if link.Query().Has("return_to") {
			t.Fatal(v)
		}
	}
}
