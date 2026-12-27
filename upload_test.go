package goph_test

import (
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/melbahja/goph/v2"
	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
)

// sftpFiles stores uploads in memory and fails to close them with closeErr.
type sftpFiles struct {
	sftp.FileWriter
	closeErr error
}

type sftpFile struct {
	io.WriterAt
	closeErr error
}

func (f sftpFiles) Filewrite(r *sftp.Request) (io.WriterAt, error) {
	w, err := f.FileWriter.Filewrite(r)
	if err != nil {
		return nil, err
	}
	return sftpFile{w, f.closeErr}, nil
}

func (f sftpFile) Close() error { return f.closeErr }

func newSftpClient(t *testing.T, closeErr error) *goph.Client {
	t.Helper()

	signer, err := ssh.ParsePrivateKey(privateBytes)
	if err != nil {
		t.Fatal(err)
	}
	config := &ssh.ServerConfig{NoClientAuth: true}
	config.AddHostKey(signer)

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { listener.Close() })

	handlers := sftp.InMemHandler()
	handlers.FilePut = sftpFiles{handlers.FilePut, closeErr}

	go func() {
		conn, err := listener.Accept()
		if err != nil {
			return
		}
		defer conn.Close()

		_, chans, reqs, err := ssh.NewServerConn(conn, config)
		if err != nil {
			return
		}
		go ssh.DiscardRequests(reqs)

		for newChan := range chans {
			ch, reqs, err := newChan.Accept()
			if err != nil {
				return
			}
			go func() {
				for req := range reqs {
					_ = req.Reply(req.Type == "subsystem", nil)
				}
			}()
			go func() {
				server := sftp.NewRequestServer(ch, handlers)
				_ = server.Serve()
				_ = server.Close()
			}()
		}
	}()

	client, err := goph.New("melbahja", "127.0.0.1",
		goph.WithPassword("123456"),
		goph.WithPort(uint(listener.Addr().(*net.TCPAddr).Port)),
		goph.WithInsecureIgnoreHostKey(),
	)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { client.Close() })
	return client
}

func TestUpload(t *testing.T) {
	local := filepath.Join(t.TempDir(), "local.txt")
	if err := os.WriteFile(local, []byte("hello"), 0o600); err != nil {
		t.Fatal(err)
	}

	t.Run("saved", func(t *testing.T) {
		if err := newSftpClient(t, nil).Upload(local, "/remote.txt"); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
	})

	t.Run("server fails on close", func(t *testing.T) {
		err := newSftpClient(t, errors.New("quota exceeded")).Upload(local, "/remote.txt")
		if err == nil || !strings.Contains(err.Error(), "quota exceeded") {
			t.Fatalf("expected the close error of the server, got: %v", err)
		}
	})
}
