package canvas

import (
	"crypto/tls"
	"crypto/x509"
	"errors"
	"os"
)

// TLSFiles 指定画布内部连接的 CA 及当前机器的证书和私钥。
type TLSFiles struct {
	CA, Cert, Key string
}

func (f TLSFiles) config(server bool) (*tls.Config, error) {
	if f.CA == "" || f.Cert == "" || f.Key == "" {
		return nil, errors.New("canvas gRPC requires a CA, certificate and key")
	}
	pem, err := os.ReadFile(f.CA)
	roots := x509.NewCertPool()
	if err != nil || !roots.AppendCertsFromPEM(pem) {
		return nil, errors.New("canvas gRPC CA could not be loaded")
	}
	certificate, err := tls.LoadX509KeyPair(f.Cert, f.Key)
	if err != nil {
		return nil, errors.New("canvas gRPC certificate or key could not be loaded")
	}
	config := &tls.Config{MinVersion: tls.VersionTLS12, Certificates: []tls.Certificate{certificate}}
	if server {
		config.ClientAuth = tls.RequireAndVerifyClientCert
		config.ClientCAs = roots
	} else {
		config.RootCAs = roots
	}
	return config, nil
}
