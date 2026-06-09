-- Atomic balance transfer between two accounts.
-- KEYS[1] = source account key, KEYS[2] = destination account key
-- ARGV[1] = amount; returns { ok(0/1), srcBalance, dstBalance, reason }
local amt = tonumber(ARGV[1])
if amt == nil or amt <= 0 then
    return { 0, -1, -1, "INVALID_AMOUNT" }
end

local srcBal = tonumber(redis.call("GET", KEYS[1]) or "0")
if srcBal < amt then
    -- Read-check decided inside the script: no other client can interleave.
    return { 0, srcBal, tonumber(redis.call("GET", KEYS[2]) or "0"), "INSUFFICIENT_FUNDS" }
end

redis.call("DECRBY", KEYS[1], amt)
redis.call("INCRBY", KEYS[2], amt)
return { 1, tonumber(redis.call("GET", KEYS[1])), tonumber(redis.call("GET", KEYS[2])), "OK" }
