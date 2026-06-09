package com.starci.geoapi;

import org.springframework.data.redis.core.StringRedisTemplate;
import org.springframework.web.bind.annotation.GetMapping;
import org.springframework.web.bind.annotation.PathVariable;
import org.springframework.web.bind.annotation.PostMapping;
import org.springframework.web.bind.annotation.RequestBody;
import org.springframework.web.bind.annotation.RequestParam;
import org.springframework.web.bind.annotation.RestController;

import java.util.List;
import java.util.Map;

@RestController
public class GeoController {

    private final GeoService geo;
    private final StringRedisTemplate redis;

    public GeoController(GeoService geo, StringRedisTemplate redis) {
        this.geo = geo;
        this.redis = redis;
    }

    @GetMapping("/health")
    public Map<String, Object> health() {
        return Map.of("status", "ok");
    }

    public record SeedRequest(long balance) {}

    @PostMapping("/accounts/{id}/seed")
    public Map<String, Object> seed(@PathVariable String id, @RequestBody SeedRequest body) {
        redis.opsForValue().set("acct:" + id, String.valueOf(body.balance()));
        return Map.of("id", id, "balance", body.balance());
    }

    @GetMapping("/accounts/{id}")
    public Map<String, Object> getAccount(@PathVariable String id) {
        String v = redis.opsForValue().get("acct:" + id);
        return Map.of("id", id, "balance", v == null ? 0L : Long.parseLong(v));
    }

    public record TransferRequest(String from, String to, long amount) {}

    @PostMapping("/accounts/transfer")
    public GeoService.TransferResult transfer(@RequestBody TransferRequest body) {
        return geo.transfer(body.from(), body.to(), body.amount());
    }

    public record GeoAddRequest(String member, double lng, double lat) {}

    @PostMapping("/geo/{key}")
    public Map<String, Object> geoAdd(@PathVariable String key, @RequestBody GeoAddRequest body) {
        long count = geo.geoAdd(key, body.member(), body.lng(), body.lat());
        return Map.of("key", key, "count", count);
    }

    @GetMapping("/geo/{key}/pos/{member}")
    public Map<String, Object> geoPos(@PathVariable String key, @PathVariable String member) {
        return Map.of("key", key, "member", member, "[[lng,lat]]", geo.geoPos(key, member));
    }

    @GetMapping("/geo/{key}/nearby")
    public Map<String, Object> nearby(@PathVariable String key,
                                      @RequestParam double lng,
                                      @RequestParam double lat,
                                      @RequestParam(defaultValue = "5") double radiusKm) {
        List<GeoService.Nearby> rows = geo.geoNearby(key, lng, lat, radiusKm);
        return Map.of("key", key, "nearby", rows);
    }
}
