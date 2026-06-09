package com.starci.redisdemo;

import org.springframework.data.redis.connection.stream.MapRecord;
import org.springframework.data.redis.connection.stream.StreamRecords;
import org.springframework.data.redis.connection.stream.RecordId;
import org.springframework.data.redis.core.StringRedisTemplate;
import org.springframework.data.redis.core.ZSetOperations;
import org.springframework.web.bind.annotation.*;

import java.time.Duration;
import java.util.*;

@RestController
public class RedisController {

    private final StringRedisTemplate redis;

    public RedisController(StringRedisTemplate redis) {
        this.redis = redis;
    }

    @GetMapping("/health")
    public Map<String, Object> health() {
        return Map.of("status", "ok");
    }

    // ───── Strings ─────
    @PostMapping("/strings/{key}")
    public Map<String, Object> stringSet(@PathVariable String key, @RequestBody Map<String, Object> body) {
        String value = String.valueOf(body.get("value"));
        Object ttl = body.get("ttlSec");
        if (ttl != null) {
            redis.opsForValue().set(key, value, Duration.ofSeconds(((Number) ttl).longValue()));
        } else {
            redis.opsForValue().set(key, value);
        }
        return Map.of("key", key, "value", value);
    }

    @GetMapping("/strings/{key}")
    public Map<String, Object> stringGet(@PathVariable String key) {
        String value = redis.opsForValue().get(key);
        Map<String, Object> out = new HashMap<>();
        out.put("key", key);
        out.put("value", value);
        return out;
    }

    // INCR is an atomic server-side counter; return the raw Long so the JSON value is a number.
    @PostMapping("/strings/{key}/incr")
    public Map<String, Object> stringIncr(@PathVariable String key) {
        Long next = redis.opsForValue().increment(key);
        return Map.of("key", key, "value", next);
    }

    // ───── Lists ─────
    @PostMapping("/lists/{key}/lpush")
    public Map<String, Object> listLpush(@PathVariable String key, @RequestBody Map<String, List<String>> body) {
        Long length = redis.opsForList().leftPushAll(key, body.get("values"));
        return Map.of("key", key, "length", length);
    }

    @GetMapping("/lists/{key}/range")
    public Map<String, Object> listRange(@PathVariable String key,
                                         @RequestParam(defaultValue = "0") long start,
                                         @RequestParam(defaultValue = "-1") long stop) {
        List<String> values = redis.opsForList().range(key, start, stop);
        return Map.of("key", key, "values", values == null ? List.of() : values);
    }

    // ───── Hashes ─────
    @PostMapping("/hashes/{key}")
    public Map<String, Object> hashSet(@PathVariable String key, @RequestBody Map<String, String> fields) {
        redis.opsForHash().putAll(key, fields);
        return Map.of("key", key, "fields_count", fields.size());
    }

    @GetMapping("/hashes/{key}")
    public Map<String, Object> hashGetAll(@PathVariable String key) {
        Map<Object, Object> fields = redis.opsForHash().entries(key);
        return Map.of("key", key, "fields", fields);
    }

    // ───── Sets ─────
    @PostMapping("/sets/{key}/sadd")
    public Map<String, Object> setAdd(@PathVariable String key, @RequestBody Map<String, List<String>> body) {
        List<String> members = body.get("members");
        Long count = redis.opsForSet().add(key, members.toArray(new String[0]));
        return Map.of("key", key, "count", count);
    }

    @GetMapping("/sets/{key}/members")
    public Map<String, Object> setMembers(@PathVariable String key) {
        Set<String> members = redis.opsForSet().members(key);
        return Map.of("key", key, "members", members == null ? Set.of() : members);
    }

    @PostMapping("/sets/inter")
    public Map<String, Object> setInter(@RequestBody Map<String, List<String>> body) {
        List<String> keys = body.get("keys");
        // SINTER computes the intersection server-side.
        Set<String> members = redis.opsForSet().intersect(keys.get(0), keys.subList(1, keys.size()));
        return Map.of("keys", keys, "members", members == null ? Set.of() : members);
    }

    // ───── Sorted sets ─────
    @PostMapping("/zsets/{key}/zadd")
    public Map<String, Object> zsetAdd(@PathVariable String key, @RequestBody Map<String, Object> body) {
        String member = String.valueOf(body.get("member"));
        double score = ((Number) body.get("score")).doubleValue();
        Boolean added = redis.opsForZSet().add(key, member, score);
        return Map.of("key", key, "count", Boolean.TRUE.equals(added) ? 1 : 0);
    }

    @GetMapping("/zsets/{key}/top")
    public Map<String, Object> zsetTop(@PathVariable String key, @RequestParam(defaultValue = "10") int n) {
        Set<ZSetOperations.TypedTuple<String>> raw =
                redis.opsForZSet().reverseRangeWithScores(key, 0, n - 1);
        List<Map<String, Object>> top = new ArrayList<>();
        if (raw != null) {
            for (ZSetOperations.TypedTuple<String> t : raw) {
                Map<String, Object> e = new LinkedHashMap<>();
                e.put("member", t.getValue());
                e.put("score", t.getScore());
                top.add(e);
            }
        }
        return Map.of("key", key, "top", top);
    }

    @GetMapping("/zsets/{key}/rank/{member}")
    public Map<String, Object> zsetRank(@PathVariable String key, @PathVariable String member) {
        Long rank = redis.opsForZSet().reverseRank(key, member);
        Map<String, Object> out = new HashMap<>();
        out.put("key", key);
        out.put("member", member);
        out.put("rank", rank);
        return out;
    }

    // ───── Streams ─────
    @PostMapping("/streams/{key}")
    public Map<String, Object> streamAdd(@PathVariable String key, @RequestBody Map<String, String> fields) {
        MapRecord<String, String, String> record = StreamRecords.mapBacked(fields).withStreamKey(key);
        RecordId id = redis.opsForStream().add(record);
        return Map.of("key", key, "id", id == null ? null : id.getValue());
    }

    @GetMapping("/streams/{key}/range")
    public Map<String, Object> streamRange(@PathVariable String key,
                                           @RequestParam(defaultValue = "10") long count) {
        // XREVRANGE newest-first, bounded by count.
        List<MapRecord<String, Object, Object>> records =
                redis.opsForStream().reverseRange(key,
                        org.springframework.data.domain.Range.unbounded(),
                        org.springframework.data.redis.connection.Limit.limit().count((int) count));
        List<Map<String, Object>> entries = new ArrayList<>();
        if (records != null) {
            for (MapRecord<String, Object, Object> rec : records) {
                Map<String, Object> e = new LinkedHashMap<>();
                e.put("id", rec.getId().getValue());
                e.put("fields", rec.getValue());
                entries.add(e);
            }
        }
        return Map.of("key", key, "entries", entries);
    }
}
