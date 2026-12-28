package main

import (
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"strconv"
	"strings"
	"unicode/utf8"
)

// A problem is what is answered when something is wrong.
type problem struct {
	status int
	code   string
}

func (p problem) Error() string { return p.code }

var (
	badJSON    = problem{400, "bad_json"}
	missingKey = problem{400, "missing_key"}
	notFound   = problem{404, "not_found"}
	soldOut    = problem{409, "sold_out"}
	wrongState = problem{409, "wrong_state"}
	invalid    = problem{422, "invalid"}
	keyReused  = problem{422, "key_reused"}
)

type handler func(r *http.Request) (status int, answer any, err error)

func (h handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	status, answer, err := h(r)
	if err != nil {
		var p problem
		if !errors.As(err, &p) {
			log.Println(r.Method, r.URL, err)
			p = problem{500, "internal"}
		}
		status, answer = p.status, map[string]string{"error": p.code}
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(answer)
}

func (s *server) routes() http.Handler {
	mux := http.NewServeMux()
	mux.Handle("POST /events", handler(s.postEvent))
	mux.Handle("GET /events/{id}", handler(s.getEvent))
	mux.Handle("GET /events/{id}/report", handler(s.getReport))
	mux.Handle("POST /orders", handler(s.postOrder))
	mux.Handle("GET /orders", handler(s.getOrders))
	mux.Handle("GET /orders/{id}", handler(s.getOrder))
	mux.Handle("POST /orders/{id}/pay", handler(s.postPay))
	mux.Handle("POST /orders/{id}/cancel", handler(s.postCancel))
	mux.Handle("/", handler(func(*http.Request) (int, any, error) { return 0, nil, notFound }))
	return mux
}

func read(r *http.Request, into any) error {
	body, err := io.ReadAll(r.Body)
	if err != nil {
		return err
	}
	if !json.Valid(body) {
		return badJSON
	}
	if json.Unmarshal(body, into) != nil {
		return invalid
	}
	return nil
}

func pathID(r *http.Request) (int64, error) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		return 0, notFound
	}
	return id, nil
}

func within(n *int64, low, high int64) bool { return n != nil && *n >= low && *n <= high }

func isEmail(s *string) bool {
	if s == nil {
		return false
	}
	at := strings.IndexByte(*s, '@')
	return at > 0 && at < len(*s)-1
}

func (s *server) postEvent(r *http.Request) (int, any, error) {
	var in struct {
		Name            *string
		Price, Capacity *int64
	}
	if err := read(r, &in); err != nil {
		return 0, nil, err
	}
	if in.Name == nil || strings.TrimSpace(*in.Name) == "" || utf8.RuneCountInString(*in.Name) > 100 ||
		!within(in.Price, 1, 10_000_000) || !within(in.Capacity, 1, 100_000) {
		return 0, nil, invalid
	}
	event, err := s.makeEvent(r.Context(), *in.Name, *in.Price, *in.Capacity)
	return 201, event, err
}

func (s *server) getEvent(r *http.Request) (int, any, error) {
	id, err := pathID(r)
	if err != nil {
		return 0, nil, err
	}
	event, err := readEvent(r.Context(), s.db, id)
	return 200, event, err
}

func (s *server) getReport(r *http.Request) (int, any, error) {
	id, err := pathID(r)
	if err != nil {
		return 0, nil, err
	}
	report, err := s.report(r.Context(), id)
	return 200, report, err
}

func (s *server) postOrder(r *http.Request) (int, any, error) {
	key := r.Header.Get("Idempotency-Key")
	if key == "" {
		return 0, nil, missingKey
	}
	var in struct {
		Event    *int64
		Email    *string
		Quantity *int64
	}
	if err := read(r, &in); err != nil {
		return 0, nil, err
	}
	if len(key) > 100 || in.Event == nil || !isEmail(in.Email) || !within(in.Quantity, 1, 10) {
		return 0, nil, invalid
	}
	order, err := s.makeOrder(r.Context(), key, *in.Event, *in.Email, *in.Quantity)
	return 201, order, err
}

func (s *server) getOrder(r *http.Request) (int, any, error) {
	id, err := pathID(r)
	if err != nil {
		return 0, nil, err
	}
	order, err := readOrder(r.Context(), s.db, "id = $1", id)
	return 200, order, err
}

func (s *server) getOrders(r *http.Request) (int, any, error) {
	event, err := strconv.ParseInt(r.URL.Query().Get("event"), 10, 64)
	if err != nil {
		return 0, nil, invalid
	}
	before := int64(1<<63 - 1)
	if b := r.URL.Query().Get("before"); b != "" {
		if before, err = strconv.ParseInt(b, 10, 64); err != nil {
			return 0, nil, invalid
		}
	}
	if _, err := readEvent(r.Context(), s.db, event); err != nil {
		return 0, nil, err
	}
	orders, err := readOrders(r.Context(), s.db, event, before)
	return 200, map[string]any{"orders": orders}, err
}

func (s *server) postPay(r *http.Request) (int, any, error) {
	id, err := pathID(r)
	if err != nil {
		return 0, nil, err
	}
	order, err := s.change(r.Context(), id, s.pay)
	return 200, order, err
}

func (s *server) postCancel(r *http.Request) (int, any, error) {
	id, err := pathID(r)
	if err != nil {
		return 0, nil, err
	}
	order, err := s.change(r.Context(), id, s.cancel)
	return 200, order, err
}
