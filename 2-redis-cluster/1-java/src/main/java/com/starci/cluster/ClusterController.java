package com.starci.cluster;

import org.springframework.data.redis.connection.RedisClusterConnection;
import org.springframework.data.redis.connection.RedisClusterNode;
import org.springframework.data.redis.core.StringRedisTemplate;
import org.springframework.http.ResponseEntity;
import org.springframework.web.bind.annotation.GetMapping;
import org.springframework.web.bind.annotation.PathVariable;
import org.springframework.web.bind.annotation.PostMapping;
import org.springframework.web.bind.annotation.RequestBody;
import org.springframework.web.bind.annotation.RestController;

import java.util.LinkedHashMap;
import java.util.Map;

/**
 * REST surface for the cluster-client. Lettuce (under StringRedisTemplate) caches
 * the slot to node table and routes each command to the owning master.
 */
@RestController
public class ClusterController {

    private final StringRedisTemplate redis;

    public ClusterController(StringRedisTemplate redis) {
        this.redis = redis;
    }

    /** Reports that the HTTP service is up; does not verify cluster health. */
    @GetMapping("/health")
    public Map<String, Object> health() {
        return Map.of("status", "ok");
    }

    /**
     * Writes a key/value to the cluster and returns the key, value, and its slot.
     * Lettuce (under StringRedisTemplate) computes the slot via CRC16 and routes the
     * SET to the master that owns it — routing is transparent to this method.
     *
     * @param key  Redis key from the URL path.
     * @param body Request body carrying the value to store.
     * @return Ordered map with fields: key, value, slot.
     */
    @PostMapping("/set/{key}")
    public Map<String, Object> set(@PathVariable String key, @RequestBody SetBody body) {
        String value = body == null || body.value() == null ? "" : body.value(); // guard null body
        redis.opsForValue().set(key, value); // Lettuce routes to the master owning the key's slot
        return ordered(key, value, SlotCalculator.slotForKey(key));
    }

    /**
     * Reads a key from the cluster and returns it together with its slot.
     * The slot is computed offline (no extra Redis hop) so callers can correlate
     * which master served the read without inspecting cluster topology manually.
     *
     * @param key Redis key from the URL path.
     * @return Ordered map with fields: key, value, slot.
     */
    @GetMapping("/get/{key}")
    public Map<String, Object> get(@PathVariable String key) {
        String value = redis.opsForValue().get(key); // Lettuce routes to the correct master
        return ordered(key, value, SlotCalculator.slotForKey(key));
    }

    /**
     * Computes the Redis Cluster slot for a key offline (no Redis round-trip).
     * Useful for verifying that the slot reported by /set and /get matches the spec
     * formula {@code CRC16(hashTag(key)) % 16384} independently of the running cluster.
     *
     * @param key Redis key from the URL path.
     * @return Map with fields: key, slot.
     */
    @GetMapping("/slot/{key}")
    public Map<String, Object> slot(@PathVariable String key) {
        Map<String, Object> out = new LinkedHashMap<>();
        out.put("key", key);
        out.put("slot", SlotCalculator.slotForKey(key));
        return out;
    }

    /**
     * Forwards {@code CLUSTER INFO} from the first reachable cluster node.
     * Callers use this to verify {@code cluster_state:ok} and
     * {@code cluster_slots_assigned:16384} before running the test flows.
     *
     * @return Response containing the raw CLUSTER INFO string.
     */
    @GetMapping("/cluster/info")
    public ResponseEntity<Map<String, Object>> clusterInfo() {
        try (RedisClusterConnection conn = redis.getConnectionFactory().getClusterConnection()) {
            RedisClusterNode node = conn.clusterGetNodes().iterator().next(); // pick any node
            String info = conn.clusterGetClusterInfo().toString();
            // Fall back to a raw command if the structured form is unavailable.
            if (info == null || info.isBlank()) {
                info = new String((byte[]) conn.execute("CLUSTER", "INFO".getBytes()));
            }
            return ResponseEntity.ok(Map.of("info", info));
        }
    }

    /**
     * Forwards {@code CLUSTER NODES} from the first reachable cluster node.
     * The raw output lists every node with its role, ID, address, and slot ranges —
     * useful for confirming the expected 3-master + 3-replica topology formed.
     *
     * @return Response containing the raw CLUSTER NODES string.
     */
    @GetMapping("/cluster/nodes")
    public ResponseEntity<Map<String, Object>> clusterNodes() {
        try (RedisClusterConnection conn = redis.getConnectionFactory().getClusterConnection()) {
            Object raw = conn.execute("CLUSTER", "NODES".getBytes()); // raw bytes from any node
            String nodes = raw instanceof byte[] bytes ? new String(bytes) : String.valueOf(raw);
            return ResponseEntity.ok(Map.of("nodes", nodes));
        }
    }

    /**
     * Builds an ordered response map with the canonical field order: key, value, slot.
     * Using LinkedHashMap preserves insertion order so JSON serialization is stable.
     *
     * @param key   Redis key.
     * @param value Stored value (may be null when the key does not exist).
     * @param slot  Pre-computed cluster slot for the key.
     * @return Ordered map ready for JSON serialization.
     */
    private static Map<String, Object> ordered(String key, String value, int slot) {
        Map<String, Object> out = new LinkedHashMap<>();
        out.put("key", key);
        out.put("value", value);
        out.put("slot", slot);
        return out;
    }

    /** Request body for POST /set/{key}; carries the value to store. */
    public record SetBody(String value) {
    }
}
