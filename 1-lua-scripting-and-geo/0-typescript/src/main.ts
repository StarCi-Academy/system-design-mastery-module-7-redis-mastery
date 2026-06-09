import express, { Request, Response } from "express"
import { readFileSync } from "fs"
import { join } from "path"
import Redis from "ioredis"

// Response contract shared by all four language implementations.
type TransferResult = {
  ok: boolean
  srcBalance: number
  dstBalance: number
  reason: "OK" | "INSUFFICIENT_FUNDS" | "INVALID_AMOUNT"
}

const REDIS_HOST = process.env.REDIS_HOST ?? "redis"
const REDIS_PORT = Number(process.env.REDIS_PORT ?? "6379")
const PORT = Number(process.env.PORT ?? "3000")

const redis = new Redis({ host: REDIS_HOST, port: REDIS_PORT })

// SHA1 of transfer.lua, cached once at startup so calls use EVALSHA.
let transferSha = ""

async function loadScript(): Promise<void> {
  const script = readFileSync(join(__dirname, "..", "lua", "transfer.lua"), "utf-8")
  // SCRIPT LOAD returns the SHA1 digest; cache it so we send 40 chars per call.
  transferSha = (await redis.script("LOAD", script)) as string
  console.log(`Loaded transfer.lua sha=${transferSha}`)
}

async function runTransfer(src: string, dst: string, amount: number): Promise<TransferResult> {
  // EVALSHA runs the cached script atomically; 2 = number of KEYS that follow.
  const r = (await redis.evalsha(
    transferSha,
    2,
    `acct:${src}`, // KEYS[1] = source account key
    `acct:${dst}`, // KEYS[2] = destination account key
    amount, // ARGV[1] = amount to move
  )) as [number, number, number, string]
  return {
    ok: r[0] === 1,
    srcBalance: r[1],
    dstBalance: r[2],
    reason: r[3] as TransferResult["reason"],
  }
}

const app = express()
app.use(express.json())

app.get("/health", (_req: Request, res: Response) => {
  res.status(200).json({ status: "ok" })
})

app.post("/accounts/:id/seed", async (req: Request, res: Response) => {
  const { id } = req.params
  const balance = Number(req.body.balance ?? 0)
  await redis.set(`acct:${id}`, balance)
  res.status(200).json({ id, balance })
})

app.get("/accounts/:id", async (req: Request, res: Response) => {
  const { id } = req.params
  const balance = Number((await redis.get(`acct:${id}`)) ?? 0)
  res.status(200).json({ id, balance })
})

app.post("/accounts/transfer", async (req: Request, res: Response) => {
  const { from, to, amount } = req.body
  const result = await runTransfer(String(from), String(to), Number(amount))
  res.status(200).json(result)
})

app.post("/geo/:key", async (req: Request, res: Response) => {
  const { key } = req.params
  const { member, lng, lat } = req.body
  // GEOADD encodes (lng,lat) into a 52-bit geohash stored as the ZSET score.
  await redis.geoadd(key, Number(lng), Number(lat), String(member))
  const count = await redis.zcard(key)
  res.status(200).json({ key, count })
})

app.get("/geo/:key/pos/:member", async (req: Request, res: Response) => {
  const { key, member } = req.params
  const pos = await redis.geopos(key, member)
  res.status(200).json({ key, member, "[[lng,lat]]": pos })
})

app.get("/geo/:key/nearby", async (req: Request, res: Response) => {
  const { key } = req.params
  const lng = Number(req.query.lng)
  const lat = Number(req.query.lat)
  const radiusKm = Number(req.query.radiusKm ?? 5)
  // GEOSEARCH does a ZSET range over the geohash bbox, then haversine post-filter.
  const rows = (await redis.geosearch(
    key,
    "FROMLONLAT",
    lng,
    lat,
    "BYRADIUS",
    radiusKm,
    "km",
    "ASC",
    "WITHCOORD",
    "WITHDIST",
  )) as [string, string, [string, string]][]
  const nearby = rows.map(([m, dist, coord]) => ({
    member: m,
    dist: parseFloat(dist),
    coord: [parseFloat(coord[0]), parseFloat(coord[1])] as [number, number],
  }))
  res.status(200).json({ key, nearby })
})

async function bootstrap(): Promise<void> {
  await loadScript()
  app.listen(PORT, () => console.log(`geo-api listening on :${PORT}`))
}

void bootstrap()
