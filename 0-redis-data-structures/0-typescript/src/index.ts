import express from "express"
import { redis } from "./redis"

const app = express()
app.use(express.json())

// ───── Health ─────
app.get("/health", (_req, res) => {
    res.json({ status: "ok" })
})

// ───── Strings: cache + atomic counter ─────
app.post("/strings/:key", async (req, res) => {
    const { key } = req.params
    const { value, ttlSec } = req.body as { value: string; ttlSec?: number }
    // SET key value [EX ttl]: O(1) write of a flat blob.
    if (ttlSec) await redis.set(key, value, "EX", ttlSec)
    else await redis.set(key, value)
    res.json({ key, value })
})

app.get("/strings/:key", async (req, res) => {
    const { key } = req.params
    const value = await redis.get(key)
    res.json({ key, value })
})

app.post("/strings/:key/incr", async (req, res) => {
    const { key } = req.params
    // INCR is atomic: read-modify-write in one Redis command, no race.
    const value = await redis.incr(key)
    res.json({ key, value })
})

// ───── Lists: queue / timeline ─────
app.post("/lists/:key/lpush", async (req, res) => {
    const { key } = req.params
    const { values } = req.body as { values: string[] }
    const length = await redis.lpush(key, ...values)
    res.json({ key, length })
})

app.get("/lists/:key/range", async (req, res) => {
    const { key } = req.params
    const start = Number(req.query.start ?? 0)
    const stop = Number(req.query.stop ?? -1)
    const values = await redis.lrange(key, start, stop)
    res.json({ key, values })
})

// ───── Hashes: object field-by-field ─────
app.post("/hashes/:key", async (req, res) => {
    const { key } = req.params
    const fields = req.body as Record<string, string>
    await redis.hset(key, fields)
    res.json({ key, fields_count: Object.keys(fields).length })
})

app.get("/hashes/:key", async (req, res) => {
    const { key } = req.params
    const fields = await redis.hgetall(key)
    res.json({ key, fields })
})

// ───── Sets: membership + set algebra ─────
app.post("/sets/:key/sadd", async (req, res) => {
    const { key } = req.params
    const { members } = req.body as { members: string[] }
    const count = await redis.sadd(key, ...members)
    res.json({ key, count })
})

app.get("/sets/:key/members", async (req, res) => {
    const { key } = req.params
    const members = await redis.smembers(key)
    res.json({ key, members })
})

app.post("/sets/inter", async (req, res) => {
    const { keys } = req.body as { keys: string[] }
    // SINTER computes the intersection server-side, no app-side loop.
    const members = await redis.sinter(...keys)
    res.json({ keys, members })
})

// ───── Sorted sets: leaderboard ─────
app.post("/zsets/:key/zadd", async (req, res) => {
    const { key } = req.params
    const { member, score } = req.body as { member: string; score: number }
    const count = await redis.zadd(key, score, member)
    res.json({ key, count })
})

app.get("/zsets/:key/top", async (req, res) => {
    const { key } = req.params
    const n = Number(req.query.n ?? 10)
    // ZREVRANGE reads the top-N directly from the skip list, descending.
    const flat = await redis.zrevrange(key, 0, n - 1, "WITHSCORES")
    const top: { member: string; score: number }[] = []
    for (let i = 0; i < flat.length; i += 2) {
        top.push({ member: flat[i], score: Number(flat[i + 1]) })
    }
    res.json({ key, top })
})

app.get("/zsets/:key/rank/:member", async (req, res) => {
    const { key, member } = req.params
    const rank = await redis.zrevrank(key, member)
    res.json({ key, member, rank })
})

// ───── Streams: append-only event log ─────
app.post("/streams/:key", async (req, res) => {
    const { key } = req.params
    const fields = req.body as Record<string, string>
    const flat: string[] = []
    for (const [k, v] of Object.entries(fields)) flat.push(k, v)
    // XADD with "*" lets Redis auto-generate a time-ordered ID.
    const id = await redis.xadd(key, "*", ...flat)
    res.json({ key, id })
})

app.get("/streams/:key/range", async (req, res) => {
    const { key } = req.params
    const count = Number(req.query.count ?? 10)
    // XREVRANGE reads the most recent N entries, newest first.
    const raw = (await redis.xrevrange(key, "+", "-", "COUNT", count)) as [string, string[]][]
    const entries = raw.map(([id, arr]) => {
        const fields: Record<string, string> = {}
        for (let i = 0; i < arr.length; i += 2) fields[arr[i]] = arr[i + 1]
        return { id, fields }
    })
    res.json({ key, entries })
})

const port = Number(process.env.PORT ?? 3000)
app.listen(port, () => {
    // eslint-disable-next-line no-console
    console.log(`redis-demo-api listening on :${port}`)
})
