package effluent

import "testing"

func TestDeliveryCarriesAckAndResolveActions(t *testing.T) {
	delivery := Delivery{
		AckActions:     []string{"https://ack.example/v1/ack/a"},
		ResolveActions: []string{"https://ack.example/v1/resolve/r"},
		Digest: []DigestItem{{
			Title:          "newest",
			AckActions:     []string{"https://ack.example/v1/ack/b"},
			ResolveActions: []string{"https://ack.example/v1/resolve/s"},
		}},
	}
	if len(delivery.AckActions) != 1 || len(delivery.ResolveActions) != 1 {
		t.Fatalf("delivery actions = %#v %#v", delivery.AckActions, delivery.ResolveActions)
	}
	if len(delivery.Digest[0].AckActions) != 1 || len(delivery.Digest[0].ResolveActions) != 1 {
		t.Fatalf("digest item actions = %#v", delivery.Digest[0])
	}
}
