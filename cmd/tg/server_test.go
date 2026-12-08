package main

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/gotd/td/telegram"
)

func TestParseServerKey(t *testing.T) {
	priv, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)

	pkcs8, err := x509.MarshalPKCS8PrivateKey(priv)
	require.NoError(t, err)
	pkix, err := x509.MarshalPKIXPublicKey(&priv.PublicKey)
	require.NoError(t, err)

	for _, block := range []*pem.Block{
		{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(priv)},
		{Type: "PRIVATE KEY", Bytes: pkcs8},
		{Type: "RSA PUBLIC KEY", Bytes: x509.MarshalPKCS1PublicKey(&priv.PublicKey)},
		{Type: "PUBLIC KEY", Bytes: pkix},
	} {
		t.Run(block.Type, func(t *testing.T) {
			got, err := parseServerKey(pem.EncodeToMemory(block))
			require.NoError(t, err)
			require.True(t, priv.PublicKey.Equal(got))
		})
	}

	_, err = parseServerKey([]byte("nothing"))
	require.Error(t, err)
}

func TestApplyServer(t *testing.T) {
	priv, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)
	path := filepath.Join(t.TempDir(), "key.pem")
	require.NoError(t, os.WriteFile(path, pem.EncodeToMemory(&pem.Block{
		Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(priv),
	}), 0o600))

	var opts telegram.Options
	require.NoError(t, applyServer(&opts, Account{}))
	require.Nil(t, opts.PublicKeys, "no server: untouched")

	require.NoError(t, applyServer(&opts, Account{Server: "127.0.0.1:10443", ServerKey: path}))
	require.Equal(t, 1, opts.DC)
	require.Len(t, opts.DCList.Options, 1)
	require.Equal(t, 10443, opts.DCList.Options[0].Port)
	require.Len(t, opts.PublicKeys, 1)

	require.Error(t, applyServer(&opts, Account{Server: "127.0.0.1:10443"}), "key required")
}
