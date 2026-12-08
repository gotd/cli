package main

import (
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"net"
	"os"
	"strconv"

	"github.com/go-faster/errors"

	"github.com/gotd/td/telegram"
	"github.com/gotd/td/telegram/dcs"
	"github.com/gotd/td/tg"
)

// PEM block types of the keys parseServerKey accepts.
const (
	pemRSAPublic  = "RSA PUBLIC KEY"
	pemPublic     = "PUBLIC KEY"
	pemRSAPrivate = "RSA PRIVATE KEY"
	pemPrivate    = "PRIVATE KEY"
)

// parseServerKey reads the RSA key of a custom server from PEM: a public key
// (PKCS#1 or PKIX), or a private key whose public part is used.
func parseServerKey(data []byte) (*rsa.PublicKey, error) {
	for {
		var block *pem.Block
		block, data = pem.Decode(data)
		if block == nil {
			return nil, errors.New("no RSA key in PEM")
		}
		switch block.Type {
		case pemRSAPublic:
			return x509.ParsePKCS1PublicKey(block.Bytes)
		case pemPublic:
			k, err := x509.ParsePKIXPublicKey(block.Bytes)
			if err != nil {
				return nil, errors.Wrap(err, "parse public key")
			}
			pub, ok := k.(*rsa.PublicKey)
			if !ok {
				return nil, errors.New("not an RSA public key")
			}
			return pub, nil
		case pemRSAPrivate:
			k, err := x509.ParsePKCS1PrivateKey(block.Bytes)
			if err != nil {
				return nil, errors.Wrap(err, "parse private key")
			}
			return &k.PublicKey, nil
		case pemPrivate:
			k, err := x509.ParsePKCS8PrivateKey(block.Bytes)
			if err != nil {
				return nil, errors.Wrap(err, "parse private key")
			}
			priv, ok := k.(*rsa.PrivateKey)
			if !ok {
				return nil, errors.New("not an RSA private key")
			}
			return &priv.PublicKey, nil
		}
	}
}

// applyServer points the client at the account's custom server, if any.
func applyServer(opts *telegram.Options, acc Account) error {
	if acc.Server == "" {
		return nil
	}
	host, portStr, err := net.SplitHostPort(acc.Server)
	if err != nil {
		return errors.Wrapf(err, "server %q", acc.Server)
	}
	port, err := strconv.Atoi(portStr)
	if err != nil {
		return errors.Wrapf(err, "server port %q", portStr)
	}
	if acc.ServerKey == "" {
		return errors.New("server_key is required with server")
	}
	data, err := os.ReadFile(acc.ServerKey)
	if err != nil {
		return errors.Wrap(err, "read server key")
	}
	key, err := parseServerKey(data)
	if err != nil {
		return errors.Wrapf(err, "server key %s", acc.ServerKey)
	}
	dc := acc.ServerDC
	if dc == 0 {
		dc = 1
	}
	opts.DC = dc
	opts.DCList = dcs.List{Options: []tg.DCOption{{ID: dc, IPAddress: host, Port: port}}}
	opts.PublicKeys = []telegram.PublicKey{{RSA: key}}
	return nil
}
