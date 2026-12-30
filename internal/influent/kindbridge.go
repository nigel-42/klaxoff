package influent

import (
	"net/http"
)

// HandleHealthz writes the influent health response.
func HandleHealthz(w http.ResponseWriter, r *http.Request) {
	handleHealthz(w, r)
}

// HandleNoticePOST accepts one notice POST.
func HandleNoticePOST(w http.ResponseWriter, r *http.Request, sink Sink, keys HTTPRuntimeConfig) {
	handleNoticePOST(w, r, sink, keys)
}

// HandleActionConfirm serves an ack or resolve confirmation page.
func HandleActionConfirm(w http.ResponseWriter, r *http.Request, kind string) {
	handleActionConfirm(w, r, kind)
}

// HandleActionPOST submits an ack or resolve token.
func HandleActionPOST(w http.ResponseWriter, r *http.Request, sink ActionSink, kind string) {
	handleActionPOST(w, r, sink, kind)
}

// HashAPIKey salts and hashes a plaintext source key.
func HashAPIKey(plaintext string, sources []string) (HTTPKeyEntry, error) {
	return hashAPIKey(plaintext, sources)
}
