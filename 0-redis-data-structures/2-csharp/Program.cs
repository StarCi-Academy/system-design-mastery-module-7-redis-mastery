using StackExchange.Redis;

var builder = WebApplication.CreateBuilder(args);

var redisHost = Environment.GetEnvironmentVariable("REDIS_HOST") ?? "redis";
var redisPort = Environment.GetEnvironmentVariable("REDIS_PORT") ?? "6379";

// Register one shared connection multiplexer (thread-safe, expensive to open).
builder.Services.AddSingleton<IConnectionMultiplexer>(_ =>
    ConnectionMultiplexer.Connect($"{redisHost}:{redisPort}"));

var app = builder.Build();

IDatabase Db() => app.Services.GetRequiredService<IConnectionMultiplexer>().GetDatabase();

// ───── Health ─────
app.MapGet("/health", () => Results.Ok(new { status = "ok" }));

// ───── Strings ─────
app.MapPost("/strings/{key}", async (string key, SetStrDto dto) =>
{
    var expiry = dto.TtlSec.HasValue ? TimeSpan.FromSeconds(dto.TtlSec.Value) : (TimeSpan?)null;
    await Db().StringSetAsync(key, dto.Value, expiry);
    return Results.Ok(new { key, value = dto.Value });
});

app.MapGet("/strings/{key}", async (string key) =>
{
    var value = await Db().StringGetAsync(key);
    return Results.Ok(new { key, value = value.IsNull ? null : (string?)value });
});

// INCR is atomic server-side; return the long so the JSON value is a number.
app.MapPost("/strings/{key}/incr", async (string key) =>
{
    var value = await Db().StringIncrementAsync(key);
    return Results.Ok(new { key, value });
});

// ───── Lists ─────
app.MapPost("/lists/{key}/lpush", async (string key, ValuesDto dto) =>
{
    var values = dto.Values.Select(v => (RedisValue)v).ToArray();
    var length = await Db().ListLeftPushAsync(key, values);
    return Results.Ok(new { key, length });
});

app.MapGet("/lists/{key}/range", async (string key, long start, long stop) =>
{
    var values = await Db().ListRangeAsync(key, start, stop);
    return Results.Ok(new { key, values = values.Select(v => (string?)v) });
});

// ───── Hashes ─────
app.MapPost("/hashes/{key}", async (string key, Dictionary<string, string> fields) =>
{
    var entries = fields.Select(kv => new HashEntry(kv.Key, kv.Value)).ToArray();
    await Db().HashSetAsync(key, entries);
    return Results.Ok(new { key, fields_count = fields.Count });
});

app.MapGet("/hashes/{key}", async (string key) =>
{
    var all = await Db().HashGetAllAsync(key);
    var dict = all.ToDictionary(e => (string)e.Name!, e => (string?)e.Value);
    return Results.Ok(new { key, fields = dict });
});

// ───── Sets ─────
app.MapPost("/sets/{key}/sadd", async (string key, MembersDto dto) =>
{
    var members = dto.Members.Select(m => (RedisValue)m).ToArray();
    var count = await Db().SetAddAsync(key, members);
    return Results.Ok(new { key, count });
});

app.MapGet("/sets/{key}/members", async (string key) =>
{
    var members = await Db().SetMembersAsync(key);
    return Results.Ok(new { key, members = members.Select(m => (string?)m) });
});

app.MapPost("/sets/inter", async (KeysDto dto) =>
{
    var keys = dto.Keys.Select(k => (RedisKey)k).ToArray();
    // SINTER computes the intersection inside Redis.
    var members = await Db().SetCombineAsync(SetOperation.Intersect, keys);
    return Results.Ok(new { keys = dto.Keys, members = members.Select(m => (string?)m) });
});

// ───── Sorted sets ─────
app.MapPost("/zsets/{key}/zadd", async (string key, ZAddDto dto) =>
{
    var added = await Db().SortedSetAddAsync(key, dto.Member, dto.Score);
    return Results.Ok(new { key, count = added ? 1 : 0 });
});

app.MapGet("/zsets/{key}/top", async (string key, int n) =>
{
    // ZREVRANGE returns the top-N already sorted by Redis.
    var entries = await Db().SortedSetRangeByRankWithScoresAsync(key, 0, n - 1, Order.Descending);
    var top = entries.Select(e => new { member = (string?)e.Element, score = e.Score });
    return Results.Ok(new { key, top });
});

app.MapGet("/zsets/{key}/rank/{member}", async (string key, string member) =>
{
    var rank = await Db().SortedSetRankAsync(key, member, Order.Descending);
    return Results.Ok(new { key, member, rank });
});

// ───── Streams ─────
app.MapPost("/streams/{key}", async (string key, Dictionary<string, string> fields) =>
{
    var entries = fields.Select(kv => new NameValueEntry(kv.Key, kv.Value)).ToArray();
    var id = await Db().StreamAddAsync(key, entries);
    return Results.Ok(new { key, id = (string?)id });
});

app.MapGet("/streams/{key}/range", async (string key, int count) =>
{
    // XREVRANGE newest-first: Order.Descending swaps the positions internally.
    // minId="-" maxId="+" with Order.Descending → XREVRANGE key + - COUNT n (newest first).
    // The original code had minId="+" maxId="-" which produced XREVRANGE key - + (ascending, empty range).
    var raw = await Db().StreamRangeAsync(key, "-", "+", count, Order.Descending);
    var entries = raw.Select(e => new
    {
        id = (string?)e.Id,
        fields = e.Values.ToDictionary(v => (string)v.Name!, v => (string?)v.Value),
    });
    return Results.Ok(new { key, entries });
});

app.Run();

public record SetStrDto(string Value, int? TtlSec);
public record ValuesDto(List<string> Values);
public record MembersDto(List<string> Members);
public record KeysDto(List<string> Keys);
public record ZAddDto(string Member, double Score);
