import Redis from "ioredis"

// Single shared ioredis connection for the whole app.
export const redis = new Redis({
    host: process.env.REDIS_HOST ?? "redis",
    port: Number(process.env.REDIS_PORT ?? 6379),
})
