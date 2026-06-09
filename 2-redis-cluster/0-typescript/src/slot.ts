// CRC16-XMODEM slot computation, matching the Redis Cluster specification.
// The slot is a pure function of the key (or its hash tag), independent of the
// number of nodes, so it can be computed entirely offline.

/** Precomputed CRC16-XMODEM lookup table, built once at module load. */
const CRC16_TABLE: number[] = buildTable();

/**
 * Builds the 256-entry CRC16-XMODEM lookup table (polynomial 0x1021).
 * Precomputing avoids recomputing 8 bit-shifts per input byte on every call.
 * @returns Array of 256 CRC16 values, one per possible byte value.
 */
function buildTable(): number[] {
    const table: number[] = new Array(256);
    for (let i = 0; i < 256; i++) {
        let crc = i << 8; // start with the byte shifted into the high 8 bits
        for (let j = 0; j < 8; j++) {
            // if the MSB is set, XOR with the generator polynomial; otherwise just shift
            crc = (crc & 0x8000) !== 0 ? (crc << 1) ^ 0x1021 : crc << 1;
            crc &= 0xffff; // keep result in 16-bit range
        }
        table[i] = crc;
    }
    return table;
}

// If the key contains a non-empty {...} pair, only the substring inside the
// braces is hashed, so related keys co-locate onto the same slot.
/**
 * Extracts the hash tag from a key per the Redis Cluster spec.
 * When a key contains a non-empty `{...}` pair, only the content inside the
 * braces is hashed — this lets `{user:1}.profile` and `{user:1}.cart` land on
 * the same slot so cross-key operations (MULTI, Lua) work without CROSSSLOT.
 * @param key - The full Redis key string.
 * @returns The hash-tag substring, or the whole key if no valid tag is found.
 */
function extractHashTag(key: string): string {
    const open = key.indexOf("{");
    if (open >= 0) {
        const close = key.indexOf("}", open + 1);
        // close > open + 1 ensures the tag is non-empty (reject "{}")
        if (close > open + 1) return key.substring(open + 1, close);
    }
    return key; // no valid tag — hash the whole key
}

/**
 * Computes the Redis Cluster slot for a key using CRC16-XMODEM and 16384 slots.
 * Formula: `slot = CRC16(hashTag(key)) % 16384`. The result is independent of
 * the number of nodes, so adding/removing nodes only moves slots, never re-hashes.
 * @param key - The Redis key to map to a slot (0–16383 inclusive).
 * @returns Slot index in the range [0, 16383].
 */
export function slotForKey(key: string): number {
    const xs = extractHashTag(key); // use hash-tag substring if present
    let crc = 0;
    for (let i = 0; i < xs.length; i++) {
        // table-driven CRC16-XMODEM: fold each character into the running CRC
        crc = (crc << 8) ^ CRC16_TABLE[((crc >> 8) ^ xs.charCodeAt(i)) & 0xff];
        crc &= 0xffff; // keep result in 16-bit range after each step
    }
    return crc % 16384; // map CRC into the fixed slot space
}
