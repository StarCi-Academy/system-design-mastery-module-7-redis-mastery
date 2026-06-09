// HTTP cluster-client over a Redis Cluster built with Express + ioredis.
// Exposes the same contract as the Java / C# / Go variants:
//
//   GET  /health        -> { status: "ok" }
//   POST /set/:key      -> { key, value, slot }
//   GET  /get/:key      -> { key, value, slot }
//   GET  /slot/:key     -> { key, slot }           (offline CRC16, no Redis hop)
//   GET  /cluster/info  -> { info }
//   GET  /cluster/nodes -> { nodes }

import express, { Request, Response } from "express";
import { Cluster } from "ioredis";
import { slotForKey } from "./slot";

/**
 * Builds a cluster-aware ioredis client from the CLUSTER_NODES environment variable.
 * ioredis uses the seed list only to bootstrap — it calls `CLUSTER SLOTS` once to
 * download the slot-to-node map and caches it in memory. Subsequent commands are
 * routed directly to the owning master without a proxy round-trip.
 * @returns A configured ioredis Cluster instance ready to connect.
 */
function buildCluster(): Cluster {
    // read comma-separated "host:port" pairs from env; fall back to compose defaults
    const raw = process.env.CLUSTER_NODES ?? "redis-node-0:6379,redis-node-1:6379,redis-node-2:6379";
    const nodes = raw.split(",").map((n) => {
        const [host, port] = n.split(":");
        return { host, port: parseInt(port, 10) }; // ioredis expects numeric port
    });
    // connectTimeout gives the cluster enough time to finish bootstrapping on first start
    return new Cluster(nodes, { redisOptions: { connectTimeout: 10000 } });
}

/**
 * Bootstraps the Express application, registers all routes, and starts listening.
 * Runs as the single entry point so that the cluster client is shared across all
 * route handlers without leaking it into module scope.
 */
async function main(): Promise<void> {
    const cluster = buildCluster(); // shared cluster client — one slot-table for the process
    const app = express();
    app.use(express.json()); // parse JSON request bodies for POST /set/:key

    /** Reports that the HTTP service is up; does not verify cluster health. */
    app.get("/health", (_req: Request, res: Response) => {
        res.status(200).json({ status: "ok" });
    });

    /**
     * Writes a key/value to the cluster and returns the key, value, and its slot.
     * ioredis computes `slot = CRC16(key) % 16384`, looks up the master in the cached
     * slot-table, and forwards the SET — routing is transparent to this handler.
     */
    app.post("/set/:key(*)", async (req: Request, res: Response) => {
        const key = req.params.key;
        const value: string = req.body?.value ?? ""; // default to empty string if body omits value
        await cluster.set(key, value); // routed to the master owning the key's slot
        res.status(200).json({ key, value, slot: slotForKey(key) });
    });

    /**
     * Reads a key from the cluster and returns it together with its slot.
     * The slot is computed offline (no extra Redis hop) so callers can correlate
     * which master served the read without inspecting cluster topology manually.
     */
    app.get("/get/:key(*)", async (req: Request, res: Response) => {
        const key = req.params.key;
        const value = await cluster.get(key); // ioredis routes to the correct master
        res.status(200).json({ key, value, slot: slotForKey(key) });
    });

    /**
     * Computes the Redis Cluster slot for a key offline (no Redis round-trip).
     * Useful for verifying that the slot reported by /set and /get matches the spec
     * formula `CRC16(hashTag(key)) % 16384` independently of the running cluster.
     */
    app.get("/slot/:key(*)", (req: Request, res: Response) => {
        const key = req.params.key;
        res.status(200).json({ key, slot: slotForKey(key) });
    });

    /**
     * Forwards `CLUSTER INFO` from one master node.
     * Callers use this to verify `cluster_state:ok` and `cluster_slots_assigned:16384`
     * before running the test flows — if either field is wrong the cluster is not ready.
     */
    app.get("/cluster/info", async (_req: Request, res: Response) => {
        const node = cluster.nodes("master")[0]; // any master can answer CLUSTER INFO
        const info = node ? ((await node.call("CLUSTER", "INFO")) as string) : "no master node";
        res.status(200).json({ info });
    });

    /**
     * Forwards `CLUSTER NODES` from one master node.
     * The raw output lists every node with its role, ID, address, and slot ranges —
     * useful for confirming that the expected 3-master + 3-replica topology formed.
     */
    app.get("/cluster/nodes", async (_req: Request, res: Response) => {
        const node = cluster.nodes("master")[0]; // any master can answer CLUSTER NODES
        const nodes = node ? ((await node.call("CLUSTER", "NODES")) as string) : "no master node";
        res.status(200).json({ nodes });
    });

    const port = parseInt(process.env.PORT ?? "3000", 10);
    // bind to 0.0.0.0 so the container port is reachable from the host via published port
    app.listen(port, "0.0.0.0", () => {
        // eslint-disable-next-line no-console
        console.log(`cluster-client listening on :${port}`);
    });
}

void main();
