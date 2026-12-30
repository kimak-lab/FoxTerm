package wire

import (
	"crypto/ed25519"
	"errors"
)

// A computer has one key for its organization, which its certificate is about, and others for the computers of its user. Vouch
// shows on a connection with the first that the same computer has another one too.

// Side says which of the two computers vouches, so that what one has said cannot be sent back to it.
type Side string

const (
	ClientSide Side = "client"
	HostSide   Side = "host"
)

func (c *Conn) vouch(side Side) ([]byte, error) {
	state := c.ConnectionState()
	// Different for each connection, also with somebody in between.
	secret, err := state.ExportKeyingMaterial("EXPORTER-foxterm-own-key", nil, 32)
	if err != nil {
		return nil, err
	}
	return append([]byte("foxterm own key "+string(side)+"\x00"), secret...), nil
}

// Vouch returns what shows that this computer has key. It is good only for this connection.
func (c *Conn) Vouch(key ed25519.PrivateKey, side Side) ([]byte, error) {
	text, err := c.vouch(side)
	if err != nil {
		return nil, err
	}
	return ed25519.Sign(key, text), nil
}

// Vouched checks what the other computer has got from Vouch.
func (c *Conn) Vouched(key ed25519.PublicKey, side Side, by []byte) error {
	text, err := c.vouch(side)
	if err != nil {
		return err
	}
	if len(key) != ed25519.PublicKeySize || !ed25519.Verify(key, text, by) {
		return errors.New("The other computer has not proven its key.")
	}
	return nil
}
