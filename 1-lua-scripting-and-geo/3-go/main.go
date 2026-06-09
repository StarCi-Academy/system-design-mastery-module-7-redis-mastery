package main

import (
	"context"
	_ "embed"
	"encoding/json"
	"log"
	"net/http"
	"os"
	"strconv"
	"strings"

	"github.com/redis/go-redis/v9"
)

//go:embed lua/transfer.lua
var transferLua string

var (
	rdb         *redis.Client
	transferSha string
)

func env(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

func writeJSON(w http.ResponseWriter, code int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(body)
}

func health(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"status": "ok"})
}

type seedRequest struct {
	Balance int64 `json:"balance"`
}

func seed(w http.ResponseWriter, r *http.Request, id string) {
	var req seedRequest
	_ = json.NewDecoder(r.Body).Decode(&req)
	rdb.Set(r.Context(), "acct:"+id, req.Balance, 0)
	writeJSON(w, http.StatusOK, map[string]any{"id": id, "balance": req.Balance})
}

func getAccount(w http.ResponseWriter, r *http.Request, id string) {
	bal, _ := rdb.Get(r.Context(), "acct:"+id).Int64()
	writeJSON(w, http.StatusOK, map[string]any{"id": id, "balance": bal})
}

type transferRequest struct {
	From   string `json:"from"`
	To     string `json:"to"`
	Amount int64  `json:"amount"`
}

func transfer(w http.ResponseWriter, r *http.Request) {
	var req transferRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	// EVALSHA runs the whole script as one atomic critical section on the server.
	// KEYS = the two account keys (Cluster routing); ARGV = the amount.
	res, err := rdb.EvalSha(r.Context(), transferSha,
		[]string{"acct:" + req.From, "acct:" + req.To},
		req.Amount,
	).Result()
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	arr := res.([]any)
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":         arr[0].(int64) == 1,
		"srcBalance": arr[1].(int64),
		"dstBalance": arr[2].(int64),
		"reason":     arr[3].(string), // OK | INSUFFICIENT_FUNDS | INVALID_AMOUNT
	})
}

type geoAddRequest struct {
	Member string  `json:"member"`
	Lng    float64 `json:"lng"`
	Lat    float64 `json:"lat"`
}

func geoAdd(w http.ResponseWriter, r *http.Request, key string) {
	var req geoAddRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	// GEOADD encodes (lng,lat) into a 52-bit geohash stored as the ZSET score.
	rdb.GeoAdd(r.Context(), key, &redis.GeoLocation{
		Longitude: req.Lng, Latitude: req.Lat, Name: req.Member,
	})
	count, _ := rdb.ZCard(r.Context(), key).Result()
	writeJSON(w, http.StatusOK, map[string]any{"key": key, "count": count})
}

func geoPos(w http.ResponseWriter, r *http.Request, key, member string) {
	pos, _ := rdb.GeoPos(r.Context(), key, member).Result()
	coords := make([][]float64, 0, len(pos))
	for _, p := range pos {
		if p == nil {
			coords = append(coords, nil)
			continue
		}
		coords = append(coords, []float64{p.Longitude, p.Latitude})
	}
	writeJSON(w, http.StatusOK, map[string]any{"key": key, "member": member, "[[lng,lat]]": coords})
}

func geoNearby(w http.ResponseWriter, r *http.Request, key string) {
	lng, _ := strconv.ParseFloat(r.URL.Query().Get("lng"), 64)
	lat, _ := strconv.ParseFloat(r.URL.Query().Get("lat"), 64)
	radiusKm, _ := strconv.ParseFloat(r.URL.Query().Get("radiusKm"), 64)
	if radiusKm == 0 {
		radiusKm = 5
	}
	// GEOSEARCH = ZSET range over the geohash bounding box + haversine post-filter.
	locs, err := rdb.GeoSearchLocation(r.Context(), key, &redis.GeoSearchLocationQuery{
		GeoSearchQuery: redis.GeoSearchQuery{
			Longitude:  lng,
			Latitude:   lat,
			Radius:     radiusKm,
			RadiusUnit: "km",
			Sort:       "ASC",
		},
		WithCoord: true,
		WithDist:  true,
	}).Result()
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	nearby := make([]map[string]any, 0, len(locs))
	for _, l := range locs {
		nearby = append(nearby, map[string]any{
			"member": l.Name,
			"dist":   l.Dist,
			"coord":  []float64{l.Longitude, l.Latitude},
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"key": key, "nearby": nearby})
}

// router does minimal path matching to keep the demo dependency-free (net/http only).
func router(w http.ResponseWriter, r *http.Request) {
	p := strings.Trim(r.URL.Path, "/")
	parts := strings.Split(p, "/")

	switch {
	case p == "health" && r.Method == http.MethodGet:
		health(w, r)
	case len(parts) == 3 && parts[0] == "accounts" && parts[2] == "seed" && r.Method == http.MethodPost:
		seed(w, r, parts[1])
	case len(parts) == 2 && parts[0] == "accounts" && parts[1] == "transfer" && r.Method == http.MethodPost:
		transfer(w, r)
	case len(parts) == 2 && parts[0] == "accounts" && r.Method == http.MethodGet:
		getAccount(w, r, parts[1])
	case len(parts) == 2 && parts[0] == "geo" && r.Method == http.MethodPost:
		geoAdd(w, r, parts[1])
	case len(parts) == 4 && parts[0] == "geo" && parts[2] == "pos" && r.Method == http.MethodGet:
		geoPos(w, r, parts[1], parts[3])
	case len(parts) == 3 && parts[0] == "geo" && parts[2] == "nearby" && r.Method == http.MethodGet:
		geoNearby(w, r, parts[1])
	default:
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "not found"})
	}
}

func main() {
	rdb = redis.NewClient(&redis.Options{
		Addr: env("REDIS_HOST", "redis") + ":" + env("REDIS_PORT", "6379"),
	})

	sha, err := rdb.ScriptLoad(context.Background(), transferLua).Result()
	if err != nil {
		log.Fatalf("failed to load transfer.lua: %v", err)
	}
	transferSha = sha
	log.Printf("Loaded transfer.lua sha=%s", sha)

	port := env("PORT", "3000")
	log.Printf("geo-api listening on :%s", port)
	if err := http.ListenAndServe(":"+port, http.HandlerFunc(router)); err != nil {
		log.Fatal(err)
	}
}
