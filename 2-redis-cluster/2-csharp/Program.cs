// HTTP cluster-client over a Redis Cluster, built with ASP.NET Core Minimal API and
// StackExchange.Redis. Exposes the same contract as the TypeScript / Java / Go variants:
//
//   GET  /health          -> { status: "ok" }
//   POST /set/{key}       -> { key, value, slot }
//   GET  /get/{key}       -> { key, value, slot }
//   GET  /slot/{key}      -> { key, slot }           (offline CRC16, no Redis hop)
//   GET  /cluster/info    -> { info }
//   GET  /cluster/nodes   -> { nodes }

using ClusterClient;
using StackExchange.Redis;

var builder = WebApplication.CreateBuilder(args);

// Register a single shared ConnectionMultiplexer (thread-safe, holds the slot map).
// ConnectionMultiplexer is expensive to create (opens connections to all nodes and
// fetches the slot map) so it must be a singleton shared across all requests.
builder.Services.AddSingleton<IConnectionMultiplexer>(_ =>
{
    // read comma-separated "host:port" seed nodes from env; fall back to compose defaults
    var nodes = Environment.GetEnvironmentVariable("CLUSTER_NODES")
        ?? "redis-node-0:6379,redis-node-1:6379,redis-node-2:6379";
    var options = ConfigurationOptions.Parse(nodes);
    options.ConnectTimeout = 10000;         // allow time for cluster bootstrap on first start
    options.AbortOnConnectFail = false;     // keep retrying instead of throwing at startup
    return ConnectionMultiplexer.Connect(options);
});

var app = builder.Build();

// Reports that the HTTP service is up; does not verify cluster health.
app.MapGet("/health", () => Results.Json(new { status = "ok" }));

// Writes a key/value to the cluster and returns the key, value, and its slot.
// StackExchange.Redis in cluster mode caches the slot-to-endpoint map and routes
// each StringSetAsync to the master that owns CRC16(key) % 16384 transparently.
app.MapPost("/set/{key}", async (string key, SetBody body, IConnectionMultiplexer mux) =>
{
    var value = body?.Value ?? ""; // default to empty string when body omits value
    await mux.GetDatabase().StringSetAsync(key, value); // routed to the owning master
    return Results.Json(new { key, value, slot = SlotCalculator.SlotForKey(key) });
});

// Reads a key from the cluster and returns it together with its slot.
// The slot is computed offline (no extra Redis hop) so callers can verify routing
// without inspecting cluster topology manually.
app.MapGet("/get/{key}", async (string key, IConnectionMultiplexer mux) =>
{
    var value = await mux.GetDatabase().StringGetAsync(key); // StackExchange routes to the correct master
    return Results.Json(new { key, value = value.IsNull ? null : value.ToString(), slot = SlotCalculator.SlotForKey(key) });
});

// Computes the Redis Cluster slot for a key offline (no Redis round-trip).
// Useful for verifying that /set and /get report the same slot as this formula:
// slot = CRC16(hashTag(key)) % 16384.
app.MapGet("/slot/{key}", (string key) =>
    Results.Json(new { key, slot = SlotCalculator.SlotForKey(key) }));

// Forwards CLUSTER INFO from the first reachable endpoint.
// Callers use this to verify cluster_state:ok and cluster_slots_assigned:16384.
app.MapGet("/cluster/info", async (IConnectionMultiplexer mux) =>
{
    var server = mux.GetServer(mux.GetEndPoints()[0]); // any endpoint can answer CLUSTER INFO
    var result = await server.ExecuteAsync("CLUSTER", "INFO");
    return Results.Json(new { info = result.ToString() });
});

// Forwards CLUSTER NODES from the first reachable endpoint.
// The raw output lists every node with its role, ID, address, and slot ranges —
// useful for confirming the expected 3-master + 3-replica topology formed.
app.MapGet("/cluster/nodes", async (IConnectionMultiplexer mux) =>
{
    var server = mux.GetServer(mux.GetEndPoints()[0]); // any endpoint can answer CLUSTER NODES
    var result = await server.ExecuteAsync("CLUSTER", "NODES");
    return Results.Json(new { nodes = result.ToString() });
});

// bind to 0.0.0.0 so the container port is reachable from the host via published port
var port = Environment.GetEnvironmentVariable("PORT") ?? "3000";
app.Run($"http://0.0.0.0:{port}");

/// <summary>Request body for POST /set/{key}; carries the value to store.</summary>
public record SetBody(string? Value);
