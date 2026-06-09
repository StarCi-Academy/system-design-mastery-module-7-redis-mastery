package com.starci.cluster;

/**
 * Offline CRC16-XMODEM slot calculation matching the Redis Cluster specification.
 * The slot is a pure function of the key (or its hash tag) and is computed without
 * touching Redis.
 */
public final class SlotCalculator {

    private static final int[] CRC16_TABLE = buildTable();

    private SlotCalculator() {
    }

    /**
     * Maps a Redis key to its cluster slot using CRC16-XMODEM and 16384 hash slots.
     * Formula: {@code slot = CRC16(hashTag(key)) % 16384}. The slot is independent of
     * the number of nodes, so resharding only moves slots — it never re-hashes keys.
     *
     * @param key Redis key to compute the slot for.
     * @return Slot index in the range [0, 16383].
     */
    public static int slotForKey(String key) {
        String xs = extractHashTag(key); // use hash-tag substring if present
        int crc = 0;
        for (int i = 0; i < xs.length(); i++) {
            // table-driven CRC16-XMODEM: fold each character into the running CRC
            crc = ((crc << 8) ^ CRC16_TABLE[((crc >>> 8) ^ xs.charAt(i)) & 0xff]) & 0xffff;
        }
        return crc % 16384; // map CRC into the fixed 16384-slot space
    }

    // If the key contains a non-empty {...} pair, only the part inside the braces
    // is hashed, so related keys co-locate onto the same slot.
    /**
     * Extracts the hash tag from a key per the Redis Cluster specification.
     * When a key contains a non-empty {@code {...}} pair, only the content inside
     * the braces is hashed — this lets {@code {user:1}.profile} and
     * {@code {user:1}.cart} land on the same slot so MULTI/Lua scripts work without
     * a CROSSSLOT error.
     *
     * @param key Full Redis key string.
     * @return Hash-tag substring, or the entire key if no valid tag is found.
     */
    private static String extractHashTag(String key) {
        int open = key.indexOf('{');
        if (open >= 0) {
            int close = key.indexOf('}', open + 1);
            // close > open + 1 rejects an empty "{}" tag per the Redis spec
            if (close > open + 1) {
                return key.substring(open + 1, close);
            }
        }
        return key; // no valid tag — hash the whole key
    }

    // CRC16-XMODEM table (polynomial 0x1021), precomputed once.
    /**
     * Precomputes the 256-entry CRC16-XMODEM lookup table (polynomial 0x1021).
     * Building the table once avoids 8 bit-shift operations per input byte on every
     * {@link #slotForKey} call.
     *
     * @return Array of 256 CRC16 values, one per possible byte.
     */
    private static int[] buildTable() {
        int[] table = new int[256];
        for (int i = 0; i < 256; i++) {
            int crc = i << 8; // place byte into the high 8 bits of the 16-bit register
            for (int j = 0; j < 8; j++) {
                // if MSB is set, XOR with the generator polynomial; otherwise just shift
                crc = ((crc & 0x8000) != 0 ? (crc << 1) ^ 0x1021 : crc << 1) & 0xffff;
            }
            table[i] = crc;
        }
        return table;
    }
}
