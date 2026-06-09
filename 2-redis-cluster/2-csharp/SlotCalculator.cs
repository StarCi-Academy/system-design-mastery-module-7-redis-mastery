namespace ClusterClient;

/// <summary>
/// Offline CRC16-XMODEM slot calculation matching the Redis Cluster specification.
/// The slot is a pure function of the key (or its hash tag) and never touches Redis.
/// </summary>
public static class SlotCalculator
{
    private static readonly ushort[] Crc16Table = BuildCrc16Table();

    /// <summary>
    /// Maps a Redis key to its cluster slot using CRC16-XMODEM and 16384 hash slots.
    /// Formula: <c>slot = CRC16(HashTag(key)) % 16384</c>. The slot is a pure function
    /// of the key — independent of how many nodes the cluster currently has — so
    /// resharding only moves slots, never re-hashes keys.
    /// </summary>
    /// <param name="key">The Redis key to compute the slot for.</param>
    /// <returns>Slot index in the range [0, 16383].</returns>
    public static int SlotForKey(string key)
    {
        var xs = ExtractHashTag(key); // use hash-tag substring if present
        ushort crc = 0;
        foreach (var ch in xs)
        {
            // table-driven CRC16-XMODEM: fold each character into the running CRC
            crc = (ushort)((crc << 8) ^ Crc16Table[((crc >> 8) ^ ch) & 0xff]);
        }
        return crc % 16384; // map CRC into the fixed 16384-slot space
    }

    // Only the substring between the first '{' and the next '}' is hashed, so
    // related keys co-locate onto the same slot.
    /// <summary>
    /// Extracts the hash tag from a key per the Redis Cluster specification.
    /// When a key contains a non-empty <c>{...}</c> pair, only the content inside
    /// the braces is hashed — this lets <c>{user:1}.profile</c> and
    /// <c>{user:1}.cart</c> land on the same slot so MULTI/Lua scripts work without
    /// a CROSSSLOT error.
    /// </summary>
    /// <param name="key">Full Redis key string.</param>
    /// <returns>Hash-tag substring, or the entire key if no valid tag is found.</returns>
    private static string ExtractHashTag(string key)
    {
        var open = key.IndexOf('{');
        if (open >= 0)
        {
            var close = key.IndexOf('}', open + 1);
            // close > open + 1 rejects an empty "{}" tag per the Redis spec
            if (close > open + 1)
            {
                return key.Substring(open + 1, close - open - 1);
            }
        }
        return key; // no valid tag — hash the whole key
    }

    // Build the CRC16-XMODEM table once (polynomial 0x1021).
    /// <summary>
    /// Precomputes the 256-entry CRC16-XMODEM lookup table (polynomial 0x1021).
    /// Building the table once at class initialisation avoids 8 bit-shift operations
    /// per input byte on every <see cref="SlotForKey"/> call.
    /// </summary>
    /// <returns>Array of 256 CRC16 values, one per possible byte.</returns>
    private static ushort[] BuildCrc16Table()
    {
        var tbl = new ushort[256];
        for (var i = 0; i < 256; i++)
        {
            ushort crc = (ushort)(i << 8); // place byte into the high 8 bits of the register
            for (var j = 0; j < 8; j++)
            {
                // if MSB is set, XOR with the generator polynomial; otherwise just shift
                crc = (ushort)((crc & 0x8000) != 0 ? (crc << 1) ^ 0x1021 : crc << 1);
            }
            tbl[i] = crc;
        }
        return tbl;
    }
}
