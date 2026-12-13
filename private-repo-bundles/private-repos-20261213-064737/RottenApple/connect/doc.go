// Package connect is Rotten Apple's side of the "connect a service" contract shared with RedX and
// Gendragoon (docs/CONNECT.md). The launcher is the initiator: the person taps Connect, the launcher
// asks for their consent, makes a one-time state and a PKCE verifier, hands the person to the service
// (redx://connect?... or gendragoon://connect?...), and later trades the pairing code for a scoped,
// revocable key. If the service is not installed, the launcher offers to install it from the store
// (a signed .rarxai, installed by the launcher itself) and then resumes the same request.
//
// Nothing secret travels in a link. The verifier and the issued key are kept in a keystore.Store.
//
// What is tested here is Rotten Apple's half against a FAKE service (see util_test.go). The
// service endpoints are described by the joint design; RedX 0.4.2 does not serve /v1/connect yet.
package connect
