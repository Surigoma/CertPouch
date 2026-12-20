package main

import (
	"encoding/binary"
	"io"
	"net"
	"strings"
	"testing"

	"golang.org/x/net/dns/dnsmessage"
)

func TestServedSerialRejectsUnexpectedDNSResponses(t *testing.T) {
	for _, tc := range []struct {
		name, want string
		response   func(dnsmessage.Message) []byte
	}{
		{"truncated frame", "EOF", func(dnsmessage.Message) []byte { return []byte{0} }},
		{"truncated message", "EOF", func(dnsmessage.Message) []byte { return []byte{0, 10, 1} }},
		{"malformed message", "", func(dnsmessage.Message) []byte { return []byte{0, 1, 0} }},
		{"non-authoritative", "authoritative SOA", func(m dnsmessage.Message) []byte { m.Authoritative = false; return packDNSResponse(t, m) }},
		{"wrong ID", "authoritative SOA", func(m dnsmessage.Message) []byte { m.ID++; return packDNSResponse(t, m) }},
		{"wrong answer name", "exact SOA", func(m dnsmessage.Message) []byte {
			m.Answers[0].Header.Name = dnsmessage.MustNewName("other.test.")
			return packDNSResponse(t, m)
		}},
		{"valid SOA", "", func(m dnsmessage.Message) []byte { return packDNSResponse(t, m) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			listener, err := net.Listen("tcp4", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			defer listener.Close()
			done := make(chan error, 1)
			go func() {
				conn, err := listener.Accept()
				if err != nil {
					done <- err
					return
				}
				defer conn.Close()
				var size [2]byte
				if _, err := io.ReadFull(conn, size[:]); err != nil {
					done <- err
					return
				}
				body := make([]byte, binary.BigEndian.Uint16(size[:]))
				if _, err := io.ReadFull(conn, body); err != nil {
					done <- err
					return
				}
				var request dnsmessage.Message
				if err := request.Unpack(body); err != nil {
					done <- err
					return
				}
				m := dnsmessage.Message{Header: dnsmessage.Header{ID: request.ID, Response: true, Authoritative: true}, Questions: request.Questions, Answers: []dnsmessage.Resource{{Header: dnsmessage.ResourceHeader{Name: request.Questions[0].Name, Type: dnsmessage.TypeSOA, Class: dnsmessage.ClassINET}, Body: &dnsmessage.SOAResource{NS: dnsmessage.MustNewName("ns.example.test."), MBox: dnsmessage.MustNewName("hostmaster.example.test."), Serial: 123}}}}
				_, err = conn.Write(tc.response(m))
				done <- err
			}()
			serial, err := (nsdCommands{address: listener.Addr().String()}).ServedSerial(t.Context(), "example.test")
			if serverErr := <-done; serverErr != nil {
				t.Fatal(serverErr)
			}
			if tc.name == "valid SOA" {
				if err != nil || serial != 123 {
					t.Fatalf("valid SOA rejected: %d %v", serial, err)
				}
			} else if serial != 0 || err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("invalid SOA accepted: %d %v", serial, err)
			}
		})
	}
}

func packDNSResponse(t *testing.T, m dnsmessage.Message) []byte {
	t.Helper()
	body, err := m.Pack()
	if err != nil {
		t.Error(err)
		return nil
	}
	return append(binary.BigEndian.AppendUint16(nil, uint16(len(body))), body...)
}
