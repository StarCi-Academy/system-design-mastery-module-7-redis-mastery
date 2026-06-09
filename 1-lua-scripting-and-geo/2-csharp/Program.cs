using StackExchange.Redis;

var builder = WebApplication.CreateBuilder(args);

var redisHost = Environment.GetEnvironmentVariable("REDIS_HOST") ?? "redis";
var redisPort = Environment.GetEnvironmentVariable("REDIS_PORT") ?? "6379";
var port = Environment.GetEnvironmentVariable("PORT") ?? "3000";

// One shared multiplexer for the whole app (thread-safe, expensive to create).
var mux = await ConnectionMultiplexer.ConnectAsync($"{redisHost}:{redisPort}");
builder.Services.AddSingleton<IConnectionMultiplexer>(mux);

var app = builder.Build();
var db = mux.GetDatabase();

// Load transfer.lua once at startup and cache its SHA1 before serving traffic.
// SCRIPT LOAD is a server command, so we go through IServer, then run by SHA on IDatabase.
var luaPath = Path.Combine(AppContext.BaseDirectory, "lua", "transfer.lua");
var script = await File.ReadAllTextAsync(luaPath);
var server = mux.GetServer(mux.GetEndPoints()[0]);
byte[] transferSha = await server.ScriptLoadAsync(script);
app.Logger.LogInformation("Loaded transfer.lua sha={Sha}", Convert.ToHexString(transferSha).ToLowerInvariant());

app.MapGet("/health", () => Results.Json(new { status = "ok" }));

app.MapPost("/accounts/{id}/seed", async (string id, SeedRequest body) =>
{
    await db.StringSetAsync($"acct:{id}", body.balance);
    return Results.Json(new { id, balance = body.balance });
});

app.MapGet("/accounts/{id}", async (string id) =>
{
    var v = await db.StringGetAsync($"acct:{id}");
    long balance = v.HasValue ? (long)v : 0;
    return Results.Json(new { id, balance });
});

app.MapPost("/accounts/transfer", async (TransferRequest body) =>
{
    // EVALSHA sends only the SHA1; KEYS route the call, ARGV carries the amount.
    var raw = (RedisResult[])(await db.ScriptEvaluateAsync(
        transferSha,
        new RedisKey[] { $"acct:{body.from}", $"acct:{body.to}" },
        new RedisValue[] { body.amount }))!;

    return Results.Json(new
    {
        ok = (long)raw[0] == 1,
        srcBalance = (long)raw[1],
        dstBalance = (long)raw[2],
        reason = (string)raw[3]!,
    });
});

app.MapPost("/geo/{key}", async (string key, GeoAddRequest body) =>
{
    // GEOADD stores the point as a 52-bit geohash score in a sorted set.
    await db.GeoAddAsync(key, body.lng, body.lat, body.member);
    var count = await db.SortedSetLengthAsync(key);
    return Results.Json(new { key, count });
});

app.MapGet("/geo/{key}/pos/{member}", async (string key, string member) =>
{
    var pos = await db.GeoPositionAsync(key, member);
    var coords = pos.HasValue
        ? new[] { new[] { pos.Value.Longitude, pos.Value.Latitude } }
        : Array.Empty<double[]>();
    return Results.Json(new Dictionary<string, object>
    {
        ["key"] = key,
        ["member"] = member,
        ["[[lng,lat]]"] = coords,
    });
});

app.MapGet("/geo/{key}/nearby", async (string key, double lng, double lat, double? radiusKm) =>
{
    // GEOSEARCH = sorted-set range over the geohash bbox + haversine post-filter.
    var results = await db.GeoSearchAsync(
        key, lng, lat,
        new GeoSearchCircle(radiusKm ?? 5, GeoUnit.Kilometers),
        order: Order.Ascending);

    var nearby = results.Select(r => new
    {
        member = (string)r.Member!,
        dist = Math.Round(r.Distance ?? 0, 2),
        // Match the cross-language contract: coord is a [lng, lat] array.
        coord = new[] { r.Position?.Longitude ?? 0, r.Position?.Latitude ?? 0 },
    });
    return Results.Json(new { key, nearby });
});

app.Run($"http://0.0.0.0:{port}");

record SeedRequest(long balance);
record TransferRequest(string from, string to, long amount);
record GeoAddRequest(string member, double lng, double lat);
