package lifecycle

import (
	"encoding/json"
	"os"
	"reflect"
	"testing"
)

func TestConsumerActivationVectors(t *testing.T) {
	raw, err := os.ReadFile("../protocol/activation/vectors/consumer-cases.json")
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Cases []struct {
			Name   string         `json:"name"`
			Input  ConsumerInput  `json:"input"`
			Expect ConsumerResult `json:"expect"`
		} `json:"cases"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	if len(doc.Cases) == 0 {
		t.Fatal("missing consumer vectors")
	}
	names := map[string]bool{}
	for _, c := range doc.Cases {
		if names[c.Name] {
			t.Fatalf("duplicate consumer case %q", c.Name)
		}
		names[c.Name] = true
		t.Run(c.Name, func(t *testing.T) {
			if got := CheckPublished(c.Input); !reflect.DeepEqual(got, c.Expect) {
				t.Fatalf("got %+v, want %+v", got, c.Expect)
			}
		})
	}
}
