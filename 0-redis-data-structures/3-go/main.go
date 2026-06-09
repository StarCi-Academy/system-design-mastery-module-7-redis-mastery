package main

import (
	"context"
	"encoding/json"
	"log"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/redis/go-redis/v9"
)

// Server holds the single shared go-redis client for the whole app.
type Server struct {
	rdb *redis.Client
}

func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

func writeError(w http.ResponseWriter, status int, err error) {
	writeJSON(w, status, map[string]any{"error": err.Error()})
}

func parseIntDefault(s string, def int) int {
	if s == "" {
		return def
	}
	n, err := strconv.Atoi(s)
	if err != nil {
		return def
	}
	return n
}

func (s *Server) health(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"status": "ok"})
}

// ───── Strings ─────
func (s *Server) stringSet(w http.ResponseWriter, r *http.Request, key string) {
	var body struct {
		Value  string `json:"value"`
		TTLSec int    `json:"ttlSec"`
	}
	_ = json.NewDecoder(r.Body).Decode(&body)
	var err error
	if body.TTLSec > 0 {
		err = s.rdb.Set(r.Context(), key, body.Value, time.Duration(body.TTLSec)*time.Second).Err()
	} else {
		err = s.rdb.Set(r.Context(), key, body.Value, 0).Err()
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"key": key, "value": body.Value})
}

func (s *Server) stringGet(w http.ResponseWriter, r *http.Request, key string) {
	v, err := s.rdb.Get(r.Context(), key).Result()
	if err == redis.Nil {
		writeJSON(w, http.StatusOK, map[string]any{"key": key, "value": nil})
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"key": key, "value": v})
}

// INCR is atomic on the server: no read-modify-write race in the client.
func (s *Server) stringIncr(w http.ResponseWriter, r *http.Request, key string) {
	n, err := s.rdb.Incr(r.Context(), key).Result()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"key": key, "value": n})
}

// ───── Lists ─────
func (s *Server) listLpush(w http.ResponseWriter, r *http.Request, key string) {
	var body struct {
		Values []string `json:"values"`
	}
	_ = json.NewDecoder(r.Body).Decode(&body)
	args := make([]any, len(body.Values))
	for i, v := range body.Values {
		args[i] = v
	}
	length, err := s.rdb.LPush(r.Context(), key, args...).Result()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"key": key, "length": length})
}

func (s *Server) listRange(w http.ResponseWriter, r *http.Request, key string) {
	start := parseIntDefault(r.URL.Query().Get("start"), 0)
	stop := parseIntDefault(r.URL.Query().Get("stop"), -1)
	values, err := s.rdb.LRange(r.Context(), key, int64(start), int64(stop)).Result()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"key": key, "values": values})
}

// ───── Hashes ─────
func (s *Server) hashSet(w http.ResponseWriter, r *http.Request, key string) {
	var fields map[string]string
	_ = json.NewDecoder(r.Body).Decode(&fields)
	args := make([]any, 0, len(fields)*2)
	for k, v := range fields {
		args = append(args, k, v)
	}
	if err := s.rdb.HSet(r.Context(), key, args...).Err(); err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"key": key, "fields_count": len(fields)})
}

func (s *Server) hashGetAll(w http.ResponseWriter, r *http.Request, key string) {
	fields, err := s.rdb.HGetAll(r.Context(), key).Result()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"key": key, "fields": fields})
}

// ───── Sets ─────
func (s *Server) setAdd(w http.ResponseWriter, r *http.Request, key string) {
	var body struct {
		Members []string `json:"members"`
	}
	_ = json.NewDecoder(r.Body).Decode(&body)
	args := make([]any, len(body.Members))
	for i, m := range body.Members {
		args[i] = m
	}
	count, err := s.rdb.SAdd(r.Context(), key, args...).Result()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"key": key, "count": count})
}

func (s *Server) setMembers(w http.ResponseWriter, r *http.Request, key string) {
	members, err := s.rdb.SMembers(r.Context(), key).Result()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"key": key, "members": members})
}

func (s *Server) setInter(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Keys []string `json:"keys"`
	}
	_ = json.NewDecoder(r.Body).Decode(&body)
	members, err := s.rdb.SInter(r.Context(), body.Keys...).Result()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"keys": body.Keys, "members": members})
}

// ───── Sorted sets ─────
func (s *Server) zsetAdd(w http.ResponseWriter, r *http.Request, key string) {
	var body struct {
		Member string  `json:"member"`
		Score  float64 `json:"score"`
	}
	_ = json.NewDecoder(r.Body).Decode(&body)
	count, err := s.rdb.ZAdd(r.Context(), key, redis.Z{Score: body.Score, Member: body.Member}).Result()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"key": key, "count": count})
}

func (s *Server) zsetTop(w http.ResponseWriter, r *http.Request, key string) {
	n := parseIntDefault(r.URL.Query().Get("n"), 10)
	raw, err := s.rdb.ZRevRangeWithScores(r.Context(), key, 0, int64(n-1)).Result()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	// Map redis.Z structs to the {member, score} contract shared by all languages.
	top := make([]map[string]any, len(raw))
	for i, z := range raw {
		top[i] = map[string]any{"member": z.Member, "score": z.Score}
	}
	writeJSON(w, http.StatusOK, map[string]any{"key": key, "top": top})
}

func (s *Server) zsetRank(w http.ResponseWriter, r *http.Request, key, member string) {
	rank, err := s.rdb.ZRevRank(r.Context(), key, member).Result()
	if err == redis.Nil {
		writeJSON(w, http.StatusOK, map[string]any{"key": key, "member": member, "rank": nil})
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"key": key, "member": member, "rank": rank})
}

// ───── Streams ─────
func (s *Server) streamAdd(w http.ResponseWriter, r *http.Request, key string) {
	var fields map[string]string
	_ = json.NewDecoder(r.Body).Decode(&fields)
	values := make(map[string]any, len(fields))
	for k, v := range fields {
		values[k] = v
	}
	id, err := s.rdb.XAdd(r.Context(), &redis.XAddArgs{Stream: key, Values: values}).Result()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"key": key, "id": id})
}

func (s *Server) streamRange(w http.ResponseWriter, r *http.Request, key string) {
	count := parseIntDefault(r.URL.Query().Get("count"), 10)
	raw, err := s.rdb.XRevRangeN(r.Context(), key, "+", "-", int64(count)).Result()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	// Map redis.XMessage to the {id, fields} contract shared by all languages.
	entries := make([]map[string]any, len(raw))
	for i, m := range raw {
		entries[i] = map[string]any{"id": m.ID, "fields": m.Values}
	}
	writeJSON(w, http.StatusOK, map[string]any{"key": key, "entries": entries})
}

// router dispatches each path to the matching data-type handler.
func (s *Server) router(w http.ResponseWriter, r *http.Request) {
	p := strings.Trim(r.URL.Path, "/")
	parts := strings.Split(p, "/")

	switch {
	case r.Method == http.MethodGet && p == "health":
		s.health(w, r)
	// strings
	case r.Method == http.MethodPost && len(parts) == 3 && parts[0] == "strings" && parts[2] == "incr":
		s.stringIncr(w, r, parts[1])
	case r.Method == http.MethodPost && len(parts) == 2 && parts[0] == "strings":
		s.stringSet(w, r, parts[1])
	case r.Method == http.MethodGet && len(parts) == 2 && parts[0] == "strings":
		s.stringGet(w, r, parts[1])
	// lists
	case r.Method == http.MethodPost && len(parts) == 3 && parts[0] == "lists" && parts[2] == "lpush":
		s.listLpush(w, r, parts[1])
	case r.Method == http.MethodGet && len(parts) == 3 && parts[0] == "lists" && parts[2] == "range":
		s.listRange(w, r, parts[1])
	// hashes
	case r.Method == http.MethodPost && len(parts) == 2 && parts[0] == "hashes":
		s.hashSet(w, r, parts[1])
	case r.Method == http.MethodGet && len(parts) == 2 && parts[0] == "hashes":
		s.hashGetAll(w, r, parts[1])
	// sets
	case r.Method == http.MethodPost && len(parts) == 2 && parts[0] == "sets" && parts[1] == "inter":
		s.setInter(w, r)
	case r.Method == http.MethodPost && len(parts) == 3 && parts[0] == "sets" && parts[2] == "sadd":
		s.setAdd(w, r, parts[1])
	case r.Method == http.MethodGet && len(parts) == 3 && parts[0] == "sets" && parts[2] == "members":
		s.setMembers(w, r, parts[1])
	// zsets
	case r.Method == http.MethodPost && len(parts) == 3 && parts[0] == "zsets" && parts[2] == "zadd":
		s.zsetAdd(w, r, parts[1])
	case r.Method == http.MethodGet && len(parts) == 3 && parts[0] == "zsets" && parts[2] == "top":
		s.zsetTop(w, r, parts[1])
	case r.Method == http.MethodGet && len(parts) == 4 && parts[0] == "zsets" && parts[2] == "rank":
		s.zsetRank(w, r, parts[1], parts[3])
	// streams
	case r.Method == http.MethodPost && len(parts) == 2 && parts[0] == "streams":
		s.streamAdd(w, r, parts[1])
	case r.Method == http.MethodGet && len(parts) == 3 && parts[0] == "streams" && parts[2] == "range":
		s.streamRange(w, r, parts[1])
	default:
		writeError(w, http.StatusNotFound, errNotFound)
	}
}

var errNotFound = &simpleError{"not found"}

type simpleError struct{ msg string }

func (e *simpleError) Error() string { return e.msg }

func main() {
	host := os.Getenv("REDIS_HOST")
	if host == "" {
		host = "redis"
	}
	port := os.Getenv("REDIS_PORT")
	if port == "" {
		port = "6379"
	}
	rdb := redis.NewClient(&redis.Options{Addr: host + ":" + port})
	if err := rdb.Ping(context.Background()).Err(); err != nil {
		log.Printf("warning: initial redis ping failed: %v", err)
	}
	s := &Server{rdb: rdb}

	httpPort := os.Getenv("PORT")
	if httpPort == "" {
		httpPort = "3000"
	}
	log.Printf("redis-demo-api listening on :%s", httpPort)
	if err := http.ListenAndServe(":"+httpPort, http.HandlerFunc(s.router)); err != nil {
		log.Fatal(err)
	}
}
