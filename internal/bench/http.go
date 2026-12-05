package bench

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"github.com/sametcn99/db-benchmarks/internal/engine"
)

type HTTPWork struct {
	Scenario Scenario `json:"scenario"`
	Seed     uint64   `json:"seed"`
	Address  string   `json:"address"`
}

func handler(db engine.Store, size int) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/records/{key}", func(w http.ResponseWriter, r *http.Request) {
		key, err := strconv.ParseUint(r.PathValue("key"), 10, 64)
		if err != nil {
			http.Error(w, "Invalid key", http.StatusBadRequest)
			return
		}
		ctx := r.Context()
		status := http.StatusNoContent
		var value []byte
		switch r.Method {
		case http.MethodGet:
			value, err = db.Get(ctx, key)
			status = http.StatusOK
		case http.MethodPost, http.MethodPut:
			value, err = io.ReadAll(http.MaxBytesReader(w, r.Body, int64(size)))
			if err != nil || len(value) != size {
				http.Error(w, "Invalid record size", http.StatusBadRequest)
				return
			}
			row := engine.Record{Key: key, Value: value}
			if r.Method == http.MethodPost {
				err = db.Insert(ctx, []engine.Record{row})
				status = http.StatusCreated
			} else {
				err = db.Update(ctx, row)
			}
		case http.MethodDelete:
			err = db.Delete(ctx, key)
		default:
			w.Header().Set("Allow", "GET, POST, PUT, DELETE")
			http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
			return
		}
		switch {
		case errors.Is(err, engine.ErrMissing):
			http.Error(w, "Record not found", http.StatusNotFound)
		case errors.Is(err, engine.ErrExists):
			http.Error(w, "Record already exists", http.StatusConflict)
		case err != nil:
			http.Error(w, err.Error(), http.StatusInternalServerError)
		default:
			if r.Method == http.MethodGet {
				w.Header().Set("Content-Type", "application/octet-stream")
				w.Header().Set("Content-Length", strconv.Itoa(len(value)))
			}
			w.WriteHeader(status)
			if r.Method == http.MethodGet {
				_, _ = w.Write(value)
			}
		}
	})
	return mux
}

func measureHTTP(ctx context.Context, executable string, s Scenario, seed uint64, db engine.Store) (Result, error) {
	base := Result{Scenario: s.ID, Status: "Failed"}
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return base, err
	}
	server := &http.Server{Handler: handler(db, s.ValueBytes), ReadHeaderTimeout: 5 * time.Second}
	finished := make(chan error, 1)
	go func() { finished <- server.Serve(listener) }()
	work := HTTPWork{s, seed, listener.Addr().String()}
	request, err := json.Marshal(work)
	if err != nil {
		return base, errors.Join(err, server.Close())
	}
	cmd := exec.CommandContext(ctx, executable, "http-client")
	cmd.Stdin, cmd.Stderr = bytes.NewReader(request), os.Stderr
	raw, runErr := cmd.Output()
	shutdown, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	stopErr := server.Shutdown(shutdown)
	if stopErr != nil {
		stopErr = errors.Join(stopErr, server.Close())
	}
	serveErr := <-finished
	if errors.Is(serveErr, http.ErrServerClosed) {
		serveErr = nil
	}
	if err := errors.Join(runErr, stopErr, serveErr); err != nil {
		return base, err
	}
	var result Result
	if err := json.Unmarshal(raw, &result); err != nil {
		return base, err
	}
	if result.Scenario != s.ID {
		return base, fmt.Errorf("unexpected HTTP client result")
	}
	return result, nil
}

func RunHTTPClient(ctx context.Context, work HTTPWork) (Result, error) {
	s := work.Scenario
	host, port, err := net.SplitHostPort(work.Address)
	if err != nil || host != "127.0.0.1" || port == "" || s.Operation != "http" {
		return Result{}, fmt.Errorf("HTTP client requires an IPv4 loopback benchmark address")
	}
	if err := validateWork(Work{Schema: Version, Repeat: 1, TempDir: os.TempDir(), Scenarios: []Scenario{s}}); err != nil {
		return Result{}, err
	}
	transport := &http.Transport{
		MaxIdleConns: s.Workers, MaxIdleConnsPerHost: s.Workers,
		MaxConnsPerHost: s.Workers, IdleConnTimeout: 30 * time.Second, DisableCompression: true,
	}
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}}
	methods := map[string]string{"get": http.MethodGet, "insert": http.MethodPost, "update": http.MethodPut, "delete": http.MethodDelete}
	statuses := map[string]int{"get": http.StatusOK, "insert": http.StatusCreated, "update": http.StatusNoContent, "delete": http.StatusNoContent}
	url := "http://" + work.Address + "/records/"
	ops, outcomes, wall := execute(ctx, s, work.Seed, func(ctx context.Context, op operation, rows []engine.Record) outcome {
		var body io.Reader
		if len(rows) > 0 {
			body = bytes.NewReader(rows[0].Value)
		}
		req, err := http.NewRequestWithContext(ctx, methods[op.Kind], url+strconv.FormatUint(op.Key, 10), body)
		if err != nil {
			return outcome{err: err}
		}
		resp, err := client.Do(req)
		if err != nil {
			return outcome{err: err}
		}
		raw, err := io.ReadAll(resp.Body)
		err = errors.Join(err, resp.Body.Close())
		if resp.StatusCode != statuses[op.Kind] {
			err = errors.Join(err, fmt.Errorf("HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(raw))))
		}
		return outcome{value: raw, err: err}
	})
	return summarize(s, work.Seed, ops, outcomes, wall), nil
}
