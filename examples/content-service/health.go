package main

import (
	"fmt"
	"net/http"

	lifecycle "github.com/mohanraj00/entelos/src/lifecycle-core"
	"github.com/mohanraj00/entelos/src/lifecycle-core/protocol"
)

// HealthPath is the path of the health read.
const HealthPath = "/health"

// health is the health read. It needs no credential, so it gives no secret
// and no store content: the store kind, the key ID of the signer and the
// protocol versions of the adapter.
type health struct {
	body []byte
}

func newHealth(store, keyID string, adapter *protocol.Adapter) *health {
	return &health{body: lifecycle.Encode(lifecycle.Object{"status": "ok", "store": store, "signer_key_id": keyID,
		"protocol_versions": supportedVersions(adapter)})}
}

func (h *health) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.Write(h.body)
}

// supportedVersions gives each protocol version 1.0 to 1.9 that the adapter
// accepts. The adapter checks the version first and answers with the
// version of a supported request. The probe has no operation, so the Host
// never gets it.
func supportedVersions(adapter *protocol.Adapter) lifecycle.Array {
	versions := lifecycle.Array{}
	for minor := 0; minor <= 9; minor++ {
		version := fmt.Sprintf("1.%d", minor)
		response := adapter.Message(lifecycle.Object{"protocol": version, "request_id": "health", "operation": "", "body": lifecycle.Object{}})
		if response["protocol"] == version {
			versions = append(versions, version)
		}
	}
	return versions
}
