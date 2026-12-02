package oauth2

import (
	"context"
	"crypto/tls"
	"errors"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
)

// Options configure a Server.
type Options struct {
	// KeyFile and CertFile enable HTTPS; both or neither are given.
	KeyFile, CertFile string
	// Endpoints change the paths of the endpoints.
	Endpoints Endpoints
	// TrailingSlash, when set, makes the issuer URL always (true) or never (false) end
	// with a slash.
	TrailingSlash *bool
}

// Server is an OAuth 2 / OpenID Connect server: an issuer and its service over HTTP(S).
type Server struct {
	issuer  *Issuer
	service *Service
	tlsCfg  *tls.Config
	mu      sync.Mutex
	srv     *http.Server
	ln      net.Listener
}

// NewServer returns a server; call Start to listen.
func NewServer(opts Options) (*Server, error) {
	if (opts.KeyFile != "") != (opts.CertFile != "") {
		return nil, errors.New("Both key and cert need to be supplied to start the server with https")
	}
	var issuer *Issuer
	if opts.TrailingSlash != nil {
		issuer = NewIssuer(*opts.TrailingSlash)
	} else {
		issuer = NewIssuer()
	}
	service, err := NewService(issuer, opts.Endpoints)
	if err != nil {
		return nil, err
	}
	s := &Server{issuer: issuer, service: service}
	if opts.KeyFile != "" {
		cert, err := tls.LoadX509KeyPair(opts.CertFile, opts.KeyFile)
		if err != nil {
			return nil, err
		}
		s.tlsCfg = &tls.Config{Certificates: []tls.Certificate{cert}}
	}
	return s, nil
}

// Issuer is the server's issuer.
func (s *Server) Issuer() *Issuer { return s.issuer }

// Service is the server's service.
func (s *Server) Service() *Service { return s.service }

// Listening reports whether the server is started.
func (s *Server) Listening() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.ln != nil
}

// Address is the address the server listens on.
func (s *Server) Address() (*net.TCPAddr, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ln == nil {
		return nil, errors.New("Server is not started.")
	}
	return s.ln.Addr().(*net.TCPAddr), nil
}

// Start listens on host:port (all interfaces when host is empty; a free port for 0) and
// sets the issuer URL from it unless it is set.
func (s *Server) Start(port int, host string) error {
	s.mu.Lock()
	if s.ln != nil {
		s.mu.Unlock()
		return errors.New("Server has already been started.")
	}
	ln, err := net.Listen("tcp", net.JoinHostPort(host, strconv.Itoa(port)))
	if err != nil {
		s.mu.Unlock()
		return err
	}
	if s.tlsCfg != nil {
		ln = tls.NewListener(ln, s.tlsCfg)
	}
	s.ln = ln
	s.srv = &http.Server{Handler: s.service}
	srv := s.srv
	s.mu.Unlock()
	go func() { _ = srv.Serve(ln) }()
	if _, ok := s.issuer.URL(); !ok {
		addr, _ := s.Address()
		s.issuer.SetURL(s.issuerURL(host, addr.Port))
	}
	return nil
}

// issuerURL is buildIssuerUrl: localhost, unless the host is a specific address.
func (s *Server) issuerURL(host string, port int) string {
	scheme := "http"
	if s.tlsCfg != nil {
		scheme = "https"
	}
	hostname := "localhost"
	if host != "" && !coversLocalhost(host) {
		hostname = strings.ToLower(host)
		if strings.Contains(host, ":") {
			hostname = "[" + host + "]"
			if ip := net.ParseIP(host); ip != nil {
				hostname = "[" + ip.String() + "]"
			}
		}
	}
	u, err := ParseURL(scheme + "://" + hostname + ":" + strconv.Itoa(port))
	if err != nil {
		return scheme + "://localhost:" + strconv.Itoa(port)
	}
	return u.u.Origin()
}

func coversLocalhost(address string) bool {
	ip := net.ParseIP(address)
	switch {
	case ip == nil:
		return false
	case ip.To4() != nil && !strings.Contains(address, ":"):
		return address == "0.0.0.0" || strings.HasPrefix(address, "127.")
	default:
		return address == "::" || address == "::1"
	}
}

// Stop closes the server and unsets the issuer URL.
func (s *Server) Stop() error {
	s.mu.Lock()
	if s.ln == nil {
		s.mu.Unlock()
		return errors.New("Server is not started.")
	}
	srv := s.srv
	s.ln, s.srv = nil, nil
	s.mu.Unlock()
	err := srv.Shutdown(context.Background())
	s.issuer.ClearURL()
	return err
}
