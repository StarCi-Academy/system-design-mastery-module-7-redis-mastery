// Command redis-cluster-client exposes a small HTTP surface over a Redis Cluster
// so learners can observe CRC16 -> slot routing and hash-tag co-location.
//
// Endpoints (identical across the TypeScript / Java / C# / Go variants):
//
//	GET  /health          -> { "status": "ok" }
//	POST /set/:key        -> { "key", "value", "slot" }
//	GET  /get/:key        -> { "key", "value", "slot" }
//	GET  /slot/:key       -> { "key", "slot" }              (offline CRC16, no Redis hop)
//	GET  /cluster/info    -> { "info":  "<raw CLUSTER INFO>" }
//	GET  /cluster/nodes   -> { "nodes": "<raw CLUSTER NODES>" }
package main

import (
	"context"
	"encoding/json"
	"log"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/redis/go-redis/v9"
)

// cluster wraps the cluster-aware client. go-redis caches the slot -> node table
// at startup and routes every command to the master owning the key's slot.
type cluster struct {
	rdb *redis.ClusterClient
}

func main() {
	addrs := clusterNodes()
	rdb := redis.NewClusterClient(&redis.ClusterOptions{
		Addrs:        addrs,
		DialTimeout:  10 * time.Second,
		ReadTimeout:  5 * time.Second,
		WriteTimeout: 5 * time.Second,
	})
	cl := &cluster{rdb: rdb}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /health", cl.health)
	mux.HandleFunc("POST /set/", cl.setKey)
	mux.HandleFunc("GET /get/", cl.getKey)
	mux.HandleFunc("GET /slot/", cl.slot)
	mux.HandleFunc("GET /cluster/info", cl.clusterInfo)
	mux.HandleFunc("GET /cluster/nodes", cl.clusterNodes)

	port := getenv("PORT", "3000")
	log.Printf("cluster-client listening on :%s, seeds=%v", port, addrs)
	if err := http.ListenAndServe(":"+port, mux); err != nil {
		log.Fatal(err)
	}
}

// health reports the service is up; it does not require the cluster to be ready.
func (cl *cluster) health(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"status": "ok"})
}

// setKey writes a key/value and reports the slot it maps to. go-redis routes the
// SET to the master owning CRC16(key) mod 16384.
func (cl *cluster) setKey(w http.ResponseWriter, r *http.Request) {
	key := pathParam(r, "/set/")
	var body struct {
		Value string `json:"value"`
	}
	_ = json.NewDecoder(r.Body).Decode(&body)
	if err := cl.rdb.Set(r.Context(), key, body.Value, 0).Err(); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"key":   key,
		"value": body.Value,
		"slot":  slotForKey(key),
	})
}

// getKey reads a key and reports the slot it maps to.
func (cl *cluster) getKey(w http.ResponseWriter, r *http.Request) {
	key := pathParam(r, "/get/")
	val, err := cl.rdb.Get(r.Context(), key).Result()
	if err != nil && err != redis.Nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"key":   key,
		"value": val,
		"slot":  slotForKey(key),
	})
}

// slot computes the slot offline (no Redis round-trip) via CRC16 + hash-tag rules.
func (cl *cluster) slot(w http.ResponseWriter, r *http.Request) {
	key := pathParam(r, "/slot/")
	writeJSON(w, http.StatusOK, map[string]any{
		"key":  key,
		"slot": slotForKey(key),
	})
}

// clusterInfo forwards CLUSTER INFO from one master so callers can read cluster_state.
func (cl *cluster) clusterInfo(w http.ResponseWriter, r *http.Request) {
	out, err := cl.runOnMaster(r.Context(), "CLUSTER", "INFO")
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"info": out})
}

// clusterNodes forwards CLUSTER NODES so callers can read the per-master slot ranges.
func (cl *cluster) clusterNodes(w http.ResponseWriter, r *http.Request) {
	out, err := cl.runOnMaster(r.Context(), "CLUSTER", "NODES")
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"nodes": out})
}

// runOnMaster executes an admin command on the first reachable master.
func (cl *cluster) runOnMaster(ctx context.Context, args ...any) (string, error) {
	var out string
	err := cl.rdb.ForEachMaster(ctx, func(ctx context.Context, c *redis.Client) error {
		if out != "" {
			return nil
		}
		res, e := c.Do(ctx, args...).Text()
		if e == nil {
			out = res
		}
		return e
	})
	return out, err
}

// slotForKey reproduces the Redis Cluster formula: slot = CRC16(hashTag) mod 16384,
// where hashTag is the substring inside the first {...} if present, else the whole key.
func slotForKey(key string) int {
	return int(crc16([]byte(extractHashTag(key))) % 16384)
}

// extractHashTag returns the substring inside the first non-empty {...} pair, so
// keys like {user:1}.profile and {user:1}.cart hash to the SAME slot.
func extractHashTag(key string) string {
	open := strings.IndexByte(key, '{')
	if open >= 0 {
		closeIdx := strings.IndexByte(key[open+1:], '}')
		if closeIdx > 0 { // non-empty tag => only the tag is hashed
			return key[open+1 : open+1+closeIdx]
		}
	}
	return key
}

// crc16 implements CRC16-XMODEM (polynomial 0x1021), the variant Redis Cluster uses.
func crc16(data []byte) uint16 {
	var crc uint16
	for _, b := range data {
		crc = (crc << 8) ^ crc16Table[byte(crc>>8)^b]
	}
	return crc
}

// crc16Table is the precomputed CRC16-XMODEM lookup table.
var crc16Table = func() [256]uint16 {
	var tbl [256]uint16
	for i := 0; i < 256; i++ {
		crc := uint16(i) << 8
		for j := 0; j < 8; j++ {
			if crc&0x8000 != 0 {
				crc = (crc << 1) ^ 0x1021
			} else {
				crc <<= 1
			}
		}
		tbl[i] = crc
	}
	return tbl
}()

func pathParam(r *http.Request, prefix string) string {
	return strings.TrimPrefix(r.URL.Path, prefix)
}

func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

func clusterNodes() []string {
	raw := getenv("CLUSTER_NODES", "redis-node-0:6379,redis-node-1:6379,redis-node-2:6379")
	return strings.Split(raw, ",")
}

func getenv(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}
