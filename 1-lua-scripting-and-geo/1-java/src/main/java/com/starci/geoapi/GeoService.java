package com.starci.geoapi;

import jakarta.annotation.PostConstruct;
import org.slf4j.Logger;
import org.slf4j.LoggerFactory;
import org.springframework.core.io.ClassPathResource;
import org.springframework.data.geo.Distance;
import org.springframework.data.geo.GeoResult;
import org.springframework.data.geo.GeoResults;
import org.springframework.data.geo.Metrics;
import org.springframework.data.geo.Point;
import org.springframework.data.redis.connection.RedisGeoCommands;
import org.springframework.data.redis.core.StringRedisTemplate;
import org.springframework.data.redis.domain.geo.GeoReference;
import org.springframework.data.redis.domain.geo.GeoShape;
import org.springframework.stereotype.Service;
import org.springframework.util.StreamUtils;

import java.io.IOException;
import java.nio.charset.StandardCharsets;
import java.util.ArrayList;
import java.util.List;

/** Loads transfer.lua once on startup and exposes atomic transfer + GEO helpers. */
@Service
public class GeoService {

    private static final Logger log = LoggerFactory.getLogger(GeoService.class);

    private final StringRedisTemplate redis;
    private String transferSha = "";

    public GeoService(StringRedisTemplate redis) {
        this.redis = redis;
    }

    // Load transfer.lua once on startup, cache its SHA1 so later calls use EVALSHA.
    @PostConstruct
    public void loadScript() throws IOException {
        String script = StreamUtils.copyToString(
                new ClassPathResource("lua/transfer.lua").getInputStream(), StandardCharsets.UTF_8);
        this.transferSha = redis.execute(connection ->
                connection.scriptingCommands().scriptLoad(script.getBytes(StandardCharsets.UTF_8)), true);
        log.info("Loaded transfer.lua sha={}", transferSha);
    }

    public record TransferResult(boolean ok, long srcBalance, long dstBalance, String reason) {}

    @SuppressWarnings("unchecked")
    public TransferResult transfer(String from, String to, long amount) {
        byte[] sha = transferSha.getBytes(StandardCharsets.UTF_8);
        // EVALSHA sends only the SHA1; KEYS[] lets Cluster route, ARGV[] carries the amount.
        List<Object> r = redis.execute(connection -> connection.scriptingCommands().evalSha(
                sha,
                org.springframework.data.redis.connection.ReturnType.MULTI,
                2,
                ("acct:" + from).getBytes(StandardCharsets.UTF_8),
                ("acct:" + to).getBytes(StandardCharsets.UTF_8),
                String.valueOf(amount).getBytes(StandardCharsets.UTF_8)
        ), true);
        long ok = toLong(r.get(0));
        return new TransferResult(ok == 1L, toLong(r.get(1)), toLong(r.get(2)), toStr(r.get(3)));
    }

    public long geoAdd(String key, String member, double lng, double lat) {
        Long added = redis.opsForGeo().add(key, new Point(lng, lat), member);
        // GEOADD stores the point as a 52-bit geohash score in a sorted set; ZCARD counts members.
        return redis.opsForZSet().zCard(key) == null ? 0 : redis.opsForZSet().zCard(key);
    }

    public List<List<Double>> geoPos(String key, String member) {
        List<Point> points = redis.opsForGeo().position(key, member);
        List<List<Double>> out = new ArrayList<>();
        if (points != null) {
            for (Point p : points) {
                if (p == null) {
                    out.add(null);
                } else {
                    out.add(List.of(p.getX(), p.getY()));
                }
            }
        }
        return out;
    }

    public record Nearby(String member, double dist, List<Double> coord) {}

    public List<Nearby> geoNearby(String key, double lng, double lat, double radiusKm) {
        RedisGeoCommands.GeoSearchCommandArgs args = RedisGeoCommands.GeoSearchCommandArgs
                .newGeoSearchArgs().includeCoordinates().includeDistance().sortAscending();
        // GEOSEARCH = bounding-box ZSET range, then a haversine post-filter by radius.
        GeoResults<RedisGeoCommands.GeoLocation<String>> results = redis.opsForGeo().search(
                key,
                GeoReference.fromCoordinate(new Point(lng, lat)),
                GeoShape.byRadius(new Distance(radiusKm, Metrics.KILOMETERS)),
                args);
        List<Nearby> out = new ArrayList<>();
        if (results != null) {
            for (GeoResult<RedisGeoCommands.GeoLocation<String>> g : results.getContent()) {
                Point p = g.getContent().getPoint();
                out.add(new Nearby(g.getContent().getName(),
                        round2(g.getDistance().getValue()),
                        List.of(p.getX(), p.getY())));
            }
        }
        return out;
    }

    private static double round2(double v) {
        return Math.round(v * 100.0) / 100.0;
    }

    private static long toLong(Object o) {
        if (o instanceof Number n) return n.longValue();
        return Long.parseLong(String.valueOf(o));
    }

    private static String toStr(Object o) {
        if (o instanceof byte[] b) return new String(b, StandardCharsets.UTF_8);
        return String.valueOf(o);
    }
}
