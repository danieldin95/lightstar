/*
 * LightStar WebSSH public-key authentication (browser side).
 *
 * SSHy terminates SSH inside the browser, so a private key must never leave the
 * page. This module parses a private key, builds the SSH_MSG_USERAUTH_REQUEST
 * "publickey" packet and signs it locally. It has no dependency on the rest of
 * SSHy and can be loaded in Node.js for tests (module.exports is exported too).
 *
 * Supported keys
 *   - Ed25519: OpenSSH ("BEGIN OPENSSH PRIVATE KEY"), PKCS#8 ("BEGIN PRIVATE KEY")
 *   - RSA: OpenSSH, PKCS#1 ("BEGIN RSA PRIVATE KEY"), PKCS#8 ("BEGIN PRIVATE KEY")
 *     with rsa-sha2-256 (RFC 8332) and legacy ssh-rsa (RFC 4253) signatures
 * Passphrase protected keys are rejected with a descriptive error code; the UI
 * turns those into actionable hints.
 *
 * Errors carry a stable `code`:
 *   EMPTY, PUBLIC_KEY, PASSPHRASE, UNSUPPORTED_KEY, ECDSA_KEY, CORRUPT,
 *   MISMATCH, SESSION
 */
(function (root, factory) {
    "use strict";
    var api = factory();
    if (typeof module === "object" && module.exports) {
        module.exports = api;
    }
    if (root) {
        root.LSSSHKey = api;
    }
})(typeof window !== "undefined" ? window :
    (typeof globalThis !== "undefined" ? globalThis : this), function () {
    "use strict";

    /* ------------------------------------------------------------------ *
     * Byte helpers: SSH wire data is handled as binary strings, one code
     * unit per byte (the same convention SSHyClient.Message uses).
     * ------------------------------------------------------------------ */

    function strToBytes(s) {
        var out = new Uint8Array(s.length);
        for (var i = 0; i < s.length; i++) {
            out[i] = s.charCodeAt(i) & 0xff;
        }
        return out;
    }

    function bytesToStr(bytes) {
        var out = "";
        for (var i = 0; i < bytes.length; i++) {
            out += String.fromCharCode(bytes[i]);
        }
        return out;
    }

    function hexToStr(hex) {
        hex = String(hex).replace(/\s+/g, "");
        if (hex.length % 2 !== 0) {
            hex = "0" + hex;
        }
        var out = "";
        for (var i = 0; i < hex.length; i += 2) {
            out += String.fromCharCode(parseInt(hex.substr(i, 2), 16));
        }
        return out;
    }

    function hex(bytes) {
        var out = "";
        for (var i = 0; i < bytes.length; i++) {
            out += (bytes.charCodeAt(i) & 0xff).toString(16).padStart(2, "0");
        }
        return out;
    }

    var B64_ALPHABET = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/";

    function b64decode(text) {
        var clean = String(text).replace(/[\s\r\n]+/g, "").replace(/=+$/, "");
        var out = new Uint8Array((clean.length * 3) >> 2);
        var buffer = 0;
        var bits = 0;
        var pos = 0;
        for (var i = 0; i < clean.length; i++) {
            var value = B64_ALPHABET.indexOf(clean.charAt(i));
            if (value < 0) {
                throw keyError("CORRUPT", "私钥内容不是有效的 Base64 数据");
            }
            buffer = (buffer << 6) | value;
            bits += 6;
            if (bits >= 8) {
                bits -= 8;
                out[pos++] = (buffer >> bits) & 0xff;
            }
        }
        return out.subarray(0, pos);
    }

    function b64encode(bytes) {
        var out = "";
        for (var i = 0; i < bytes.length; i += 3) {
            var b0 = bytes[i] & 0xff;
            var b1 = i + 1 < bytes.length ? bytes[i + 1] & 0xff : 0;
            var b2 = i + 2 < bytes.length ? bytes[i + 2] & 0xff : 0;
            var triple = (b0 << 16) | (b1 << 8) | b2;
            out += B64_ALPHABET.charAt((triple >> 18) & 63) +
                B64_ALPHABET.charAt((triple >> 12) & 63);
            out += i + 1 < bytes.length ? B64_ALPHABET.charAt((triple >> 6) & 63) : "=";
            out += i + 2 < bytes.length ? B64_ALPHABET.charAt(triple & 63) : "=";
        }
        return out;
    }

    function keyError(code, message) {
        var err = new Error(message);
        err.code = code;
        return err;
    }

    /* ------------------------------------------------------------------ *
     * SSH encoding primitives
     * ------------------------------------------------------------------ */

    function packUint32(value) {
        return String.fromCharCode((value >>> 24) & 0xff, (value >>> 16) & 0xff,
            (value >>> 8) & 0xff, value & 0xff);
    }

    function packString(value) {
        return packUint32(value.length) + value;
    }

    function bytesToBigInt(bytes) {
        var value = 0n;
        for (var i = 0; i < bytes.length; i++) {
            value = (value << 8n) | BigInt(bytes.charCodeAt(i) & 0xff);
        }
        return value;
    }

    function bytesToBigIntLE(bytes) {
        var value = 0n;
        for (var i = bytes.length - 1; i >= 0; i--) {
            value = (value << 8n) | BigInt(bytes.charCodeAt(i) & 0xff);
        }
        return value;
    }

    function bigIntToBytes(value, length) {
        var out = "";
        while (value > 0n) {
            out = String.fromCharCode(Number(value & 0xffn)) + out;
            value >>= 8n;
        }
        if (length !== undefined) {
            if (out.length > length) {
                throw keyError("CORRUPT", "私钥数值长度异常");
            }
            while (out.length < length) {
                out = "\x00" + out;
            }
        }
        return out;
    }

    function bigIntToBytesLE(value, length) {
        var out = "";
        for (var i = 0; i < length; i++) {
            out += String.fromCharCode(Number(value & 0xffn));
            value >>= 8n;
        }
        return out;
    }

    // RFC 4251 mpint: two's complement, big endian, minimal length, positive
    // numbers with the high bit set get a leading zero byte.
    function mpint(value) {
        if (value === 0n) {
            return "";
        }
        var bytes = bigIntToBytes(value);
        if ((bytes.charCodeAt(0) & 0x80) !== 0) {
            bytes = "\x00" + bytes;
        }
        return bytes;
    }

    function mod(value, modulus) {
        var result = value % modulus;
        return result < 0n ? result + modulus : result;
    }

    function modPow(base, exponent, modulus) {
        var result = 1n;
        base = mod(base, modulus);
        while (exponent > 0n) {
            if (exponent & 1n) {
                result = (result * base) % modulus;
            }
            base = (base * base) % modulus;
            exponent >>= 1n;
        }
        return result;
    }

    function modInverse(value, modulus) {
        var oldR = modulus;
        var r = mod(value, modulus);
        var oldT = 0n;
        var t = 1n;
        while (r !== 0n) {
            var q = oldR / r;
            var tmp = oldR - q * r;
            oldR = r;
            r = tmp;
            tmp = oldT - q * t;
            oldT = t;
            t = tmp;
        }
        if (oldR !== 1n) {
            throw keyError("CORRUPT", "私钥参数不完整（模逆不存在）");
        }
        return mod(oldT, modulus);
    }

    /* ------------------------------------------------------------------ *
     * SHA-1 / SHA-256 / SHA-512 (BigInt implementation, small inputs only)
     * ------------------------------------------------------------------ */

    var M32 = 0xffffffffn;
    var M64 = 0xffffffffffffffffn;

    var K256 = [
        0x428a2f98n, 0x71374491n, 0xb5c0fbcfn, 0xe9b5dba5n, 0x3956c25bn, 0x59f111f1n, 0x923f82a4n, 0xab1c5ed5n,
        0xd807aa98n, 0x12835b01n, 0x243185ben, 0x550c7dc3n, 0x72be5d74n, 0x80deb1fen, 0x9bdc06a7n, 0xc19bf174n,
        0xe49b69c1n, 0xefbe4786n, 0x0fc19dc6n, 0x240ca1ccn, 0x2de92c6fn, 0x4a7484aan, 0x5cb0a9dcn, 0x76f988dan,
        0x983e5152n, 0xa831c66dn, 0xb00327c8n, 0xbf597fc7n, 0xc6e00bf3n, 0xd5a79147n, 0x06ca6351n, 0x14292967n,
        0x27b70a85n, 0x2e1b2138n, 0x4d2c6dfcn, 0x53380d13n, 0x650a7354n, 0x766a0abbn, 0x81c2c92en, 0x92722c85n,
        0xa2bfe8a1n, 0xa81a664bn, 0xc24b8b70n, 0xc76c51a3n, 0xd192e819n, 0xd6990624n, 0xf40e3585n, 0x106aa070n,
        0x19a4c116n, 0x1e376c08n, 0x2748774cn, 0x34b0bcb5n, 0x391c0cb3n, 0x4ed8aa4an, 0x5b9cca4fn, 0x682e6ff3n,
        0x748f82een, 0x78a5636fn, 0x84c87814n, 0x8cc70208n, 0x90befffan, 0xa4506cebn, 0xbef9a3f7n, 0xc67178f2n
    ];

    var K512 = [
        0x428a2f98d728ae22n, 0x7137449123ef65cdn, 0xb5c0fbcfec4d3b2fn, 0xe9b5dba58189dbbcn,
        0x3956c25bf348b538n, 0x59f111f1b605d019n, 0x923f82a4af194f9bn, 0xab1c5ed5da6d8118n,
        0xd807aa98a3030242n, 0x12835b0145706fben, 0x243185be4ee4b28cn, 0x550c7dc3d5ffb4e2n,
        0x72be5d74f27b896fn, 0x80deb1fe3b1696b1n, 0x9bdc06a725c71235n, 0xc19bf174cf692694n,
        0xe49b69c19ef14ad2n, 0xefbe4786384f25e3n, 0x0fc19dc68b8cd5b5n, 0x240ca1cc77ac9c65n,
        0x2de92c6f592b0275n, 0x4a7484aa6ea6e483n, 0x5cb0a9dcbd41fbd4n, 0x76f988da831153b5n,
        0x983e5152ee66dfabn, 0xa831c66d2db43210n, 0xb00327c898fb213fn, 0xbf597fc7beef0ee4n,
        0xc6e00bf33da88fc2n, 0xd5a79147930aa725n, 0x06ca6351e003826fn, 0x142929670a0e6e70n,
        0x27b70a8546d22ffcn, 0x2e1b21385c26c926n, 0x4d2c6dfc5ac42aedn, 0x53380d139d95b3dfn,
        0x650a73548baf63den, 0x766a0abb3c77b2a8n, 0x81c2c92e47edaee6n, 0x92722c851482353bn,
        0xa2bfe8a14cf10364n, 0xa81a664bbc423001n, 0xc24b8b70d0f89791n, 0xc76c51a30654be30n,
        0xd192e819d6ef5218n, 0xd69906245565a910n, 0xf40e35855771202an, 0x106aa07032bbd1b8n,
        0x19a4c116b8d2d0c8n, 0x1e376c085141ab53n, 0x2748774cdf8eeb99n, 0x34b0bcb5e19b48a8n,
        0x391c0cb3c5c95a63n, 0x4ed8aa4ae3418acbn, 0x5b9cca4f7763e373n, 0x682e6ff3d6b2b8a3n,
        0x748f82ee5defb2fcn, 0x78a5636f43172f60n, 0x84c87814a1f0ab72n, 0x8cc702081a6439ecn,
        0x90befffa23631e28n, 0xa4506cebde82bde9n, 0xbef9a3f7b2c67915n, 0xc67178f2e372532bn,
        0xca273eceea26619cn, 0xd186b8c721c0c207n, 0xeada7dd6cde0eb1en, 0xf57d4f7fee6ed178n,
        0x06f067aa72176fban, 0x0a637dc5a2c898a6n, 0x113f9804bef90daen, 0x1b710b35131c471bn,
        0x28db77f523047d84n, 0x32caab7b40c72493n, 0x3c9ebe0a15c9bebcn, 0x431d67c49c100d4cn,
        0x4cc5d4becb3e42b6n, 0x597f299cfc657e2an, 0x5fcb6fab3ad6faecn, 0x6c44198c4a475817n
    ];

    function rotr32(value, shift) {
        return ((value >> shift) | (value << (32n - shift))) & M32;
    }

    function rotr64(value, shift) {
        return ((value >> shift) | (value << (64n - shift))) & M64;
    }

    function digestInput(bytes, blockSize) {
        var length = bytes.length;
        var padded = length + 1 + (blockSize === 64 ? 8 : 16);
        var total = padded + ((blockSize - (padded % blockSize)) % blockSize);
        var buffer = new Uint8Array(total);
        buffer.set(bytes);
        buffer[length] = 0x80;
        return buffer;
    }

    function sha256(data) {
        var bytes = strToBytes(data);
        var buffer = digestInput(bytes, 64);
        var view = new DataView(buffer.buffer);
        view.setBigUint64(buffer.length - 8, BigInt(bytes.length) * 8n, false);

        var h = [0x6a09e667n, 0xbb67ae85n, 0x3c6ef372n, 0xa54ff53an,
            0x510e527fn, 0x9b05688cn, 0x1f83d9abn, 0x5be0cd19n];
        var w = new Array(64);
        for (var offset = 0; offset < buffer.length; offset += 64) {
            var i;
            for (i = 0; i < 16; i++) {
                w[i] = BigInt(view.getUint32(offset + i * 4, false));
            }
            for (i = 16; i < 64; i++) {
                var s0 = rotr32(w[i - 15], 7n) ^ rotr32(w[i - 15], 18n) ^ (w[i - 15] >> 3n);
                var s1 = rotr32(w[i - 2], 17n) ^ rotr32(w[i - 2], 19n) ^ (w[i - 2] >> 10n);
                w[i] = (w[i - 16] + s0 + w[i - 7] + s1) & M32;
            }
            var a = h[0], b = h[1], c = h[2], d = h[3], e = h[4], f = h[5], g = h[6], hh = h[7];
            for (i = 0; i < 64; i++) {
                var S1 = rotr32(e, 6n) ^ rotr32(e, 11n) ^ rotr32(e, 25n);
                var ch = (e & f) ^ ((~e & M32) & g);
                var t1 = (hh + S1 + ch + K256[i] + w[i]) & M32;
                var S0 = rotr32(a, 2n) ^ rotr32(a, 13n) ^ rotr32(a, 22n);
                var maj = (a & b) ^ (a & c) ^ (b & c);
                var t2 = (S0 + maj) & M32;
                hh = g;
                g = f;
                f = e;
                e = (d + t1) & M32;
                d = c;
                c = b;
                b = a;
                a = (t1 + t2) & M32;
            }
            h[0] = (h[0] + a) & M32;
            h[1] = (h[1] + b) & M32;
            h[2] = (h[2] + c) & M32;
            h[3] = (h[3] + d) & M32;
            h[4] = (h[4] + e) & M32;
            h[5] = (h[5] + f) & M32;
            h[6] = (h[6] + g) & M32;
            h[7] = (h[7] + hh) & M32;
        }
        var out = "";
        for (var j = 0; j < 8; j++) {
            out += String.fromCharCode(Number((h[j] >> 24n) & 0xffn), Number((h[j] >> 16n) & 0xffn),
                Number((h[j] >> 8n) & 0xffn), Number(h[j] & 0xffn));
        }
        return out;
    }

    function sha512(data) {
        var bytes = strToBytes(data);
        var buffer = digestInput(bytes, 128);
        var view = new DataView(buffer.buffer);
        view.setBigUint64(buffer.length - 16, 0n, false);
        view.setBigUint64(buffer.length - 8, BigInt(bytes.length) * 8n, false);

        var h = [0x6a09e667f3bcc908n, 0xbb67ae8584caa73bn, 0x3c6ef372fe94f82bn, 0xa54ff53a5f1d36f1n,
            0x510e527fade682d1n, 0x9b05688c2b3e6c1fn, 0x1f83d9abfb41bd6bn, 0x5be0cd19137e2179n];
        var w = new Array(80);
        for (var offset = 0; offset < buffer.length; offset += 128) {
            var i;
            for (i = 0; i < 16; i++) {
                w[i] = view.getBigUint64(offset + i * 8, false);
            }
            for (i = 16; i < 80; i++) {
                var s0 = rotr64(w[i - 15], 1n) ^ rotr64(w[i - 15], 8n) ^ (w[i - 15] >> 7n);
                var s1 = rotr64(w[i - 2], 19n) ^ rotr64(w[i - 2], 61n) ^ (w[i - 2] >> 6n);
                w[i] = (w[i - 16] + s0 + w[i - 7] + s1) & M64;
            }
            var a = h[0], b = h[1], c = h[2], d = h[3], e = h[4], f = h[5], g = h[6], hh = h[7];
            for (i = 0; i < 80; i++) {
                var S1 = rotr64(e, 14n) ^ rotr64(e, 18n) ^ rotr64(e, 41n);
                var ch = (e & f) ^ ((~e & M64) & g);
                var t1 = (hh + S1 + ch + K512[i] + w[i]) & M64;
                var S0 = rotr64(a, 28n) ^ rotr64(a, 34n) ^ rotr64(a, 39n);
                var maj = (a & b) ^ (a & c) ^ (b & c);
                var t2 = (S0 + maj) & M64;
                hh = g;
                g = f;
                f = e;
                e = (d + t1) & M64;
                d = c;
                c = b;
                b = a;
                a = (t1 + t2) & M64;
            }
            h[0] = (h[0] + a) & M64;
            h[1] = (h[1] + b) & M64;
            h[2] = (h[2] + c) & M64;
            h[3] = (h[3] + d) & M64;
            h[4] = (h[4] + e) & M64;
            h[5] = (h[5] + f) & M64;
            h[6] = (h[6] + g) & M64;
            h[7] = (h[7] + hh) & M64;
        }
        var out = "";
        for (var j = 0; j < 8; j++) {
            out += bigIntToBytes(h[j], 8);
        }
        return out;
    }

    function rotl32(value, shift) {
        return ((value << shift) | (value >> (32n - shift))) & M32;
    }

    function sha1(data) {
        var bytes = strToBytes(data);
        var buffer = digestInput(bytes, 64);
        var view = new DataView(buffer.buffer);
        view.setBigUint64(buffer.length - 8, BigInt(bytes.length) * 8n, false);

        var h = [0x67452301n, 0xefcdab89n, 0x98badcfen, 0x10325476n, 0xc3d2e1f0n];
        var w = new Array(80);
        for (var offset = 0; offset < buffer.length; offset += 64) {
            var i;
            for (i = 0; i < 16; i++) {
                w[i] = BigInt(view.getUint32(offset + i * 4, false));
            }
            for (i = 16; i < 80; i++) {
                w[i] = rotl32(w[i - 3] ^ w[i - 8] ^ w[i - 14] ^ w[i - 16], 1n);
            }
            var a = h[0], b = h[1], c = h[2], d = h[3], e = h[4];
            for (i = 0; i < 80; i++) {
                var f;
                var k;
                if (i < 20) {
                    f = (b & c) | ((~b & M32) & d);
                    k = 0x5a827999n;
                } else if (i < 40) {
                    f = b ^ c ^ d;
                    k = 0x6ed9eba1n;
                } else if (i < 60) {
                    f = (b & c) | (b & d) | (c & d);
                    k = 0x8f1bbcdcn;
                } else {
                    f = b ^ c ^ d;
                    k = 0xca62c1d6n;
                }
                var temp = (rotl32(a, 5n) + f + e + k + w[i]) & M32;
                e = d;
                d = c;
                c = rotl32(b, 30n);
                b = a;
                a = temp;
            }
            h[0] = (h[0] + a) & M32;
            h[1] = (h[1] + b) & M32;
            h[2] = (h[2] + c) & M32;
            h[3] = (h[3] + d) & M32;
            h[4] = (h[4] + e) & M32;
        }
        var out = "";
        for (var j = 0; j < 5; j++) {
            out += bigIntToBytes(h[j], 4);
        }
        return out;
    }

    /* ------------------------------------------------------------------ *
     * Ed25519 (RFC 8032) signatures
     * ------------------------------------------------------------------ */

    var ED_P = (1n << 255n) - 19n;
    var ED_L = (1n << 252n) + 27742317777372353535851937790883648493n;

    var ED_D = mod(-121665n * modInverse(121666n, ED_P), ED_P);
    var ED_I = modPow(2n, (ED_P - 1n) / 4n, ED_P);

    function edRecoverX(y) {
        var y2 = mod(y * y, ED_P);
        var xx = mod((y2 - 1n) * modInverse(mod(ED_D * y2 + 1n, ED_P), ED_P), ED_P);
        var x = modPow(xx, (ED_P + 3n) / 8n, ED_P);
        if (mod(x * x - xx, ED_P) !== 0n) {
            x = mod(x * ED_I, ED_P);
        }
        if (mod(x * x - xx, ED_P) !== 0n) {
            throw keyError("CORRUPT", "Ed25519 公钥点无效");
        }
        return (x & 1n) === 0n ? x : ED_P - x;
    }

    var ED_BY = mod(4n * modInverse(5n, ED_P), ED_P);
    var ED_BX = edRecoverX(ED_BY);
    var ED_BASE = {x: ED_BX, y: ED_BY, z: 1n, t: mod(ED_BX * ED_BY, ED_P)};

    function edAdd(p1, p2) {
        var a = mod((p1.y - p1.x) * (p2.y - p2.x), ED_P);
        var b = mod((p1.y + p1.x) * (p2.y + p2.x), ED_P);
        var c = mod(p1.t * 2n * ED_D * p2.t, ED_P);
        var d = mod(p1.z * 2n * p2.z, ED_P);
        var e = b - a;
        var f = d - c;
        var g = d + c;
        var h = b + a;
        return {x: mod(e * f, ED_P), y: mod(g * h, ED_P), z: mod(f * g, ED_P), t: mod(e * h, ED_P)};
    }

    function edDouble(p) {
        var a = mod(p.x * p.x, ED_P);
        var b = mod(p.y * p.y, ED_P);
        var c = mod(2n * p.z * p.z, ED_P);
        var d = mod(-a + ED_P, ED_P);
        var e = mod((p.x + p.y) * (p.x + p.y) - a - b, ED_P);
        var g = d + b;
        var f = g - c;
        var h = d - b;
        return {x: mod(e * f, ED_P), y: mod(g * h, ED_P), z: mod(f * g, ED_P), t: mod(e * h, ED_P)};
    }

    function edMul(point, scalar) {
        var result = {x: 0n, y: 1n, z: 1n, t: 0n};
        var addend = point;
        while (scalar > 0n) {
            if (scalar & 1n) {
                result = edAdd(result, addend);
            }
            addend = edDouble(addend);
            scalar >>= 1n;
        }
        return result;
    }

    function edEncode(point) {
        var zInv = modInverse(point.z, ED_P);
        var x = mod(point.x * zInv, ED_P);
        var y = mod(point.y * zInv, ED_P);
        var bytes = strToBytes(bigIntToBytesLE(y, 32));
        bytes[31] |= Number((x & 1n) * 0x80n);
        return bytesToStr(bytes);
    }

    function edClampScalar(seedDigest) {
        var bytes = strToBytes(seedDigest.substring(0, 32));
        bytes[0] &= 248;
        bytes[31] &= 127;
        bytes[31] |= 64;
        return bytesToBigIntLE(bytesToStr(bytes));
    }

    function edPublicKey(seed) {
        if (seed.length !== 32) {
            throw keyError("CORRUPT", "Ed25519 私钥长度无效");
        }
        var scalar = edClampScalar(sha512(seed));
        return edEncode(edMul(ED_BASE, scalar));
    }

    function edSign(seed, message) {
        if (seed.length !== 32) {
            throw keyError("CORRUPT", "Ed25519 私钥长度无效");
        }
        var digest = sha512(seed);
        var scalar = edClampScalar(digest);
        var prefix = digest.substring(32, 64);
        var r = mod(bytesToBigIntLE(sha512(prefix + message)), ED_L);
        var rEncoded = edEncode(edMul(ED_BASE, r));
        var aEncoded = edEncode(edMul(ED_BASE, scalar));
        var k = mod(bytesToBigIntLE(sha512(rEncoded + aEncoded + message)), ED_L);
        var s = mod(r + k * scalar, ED_L);
        return rEncoded + bigIntToBytesLE(s, 32);
    }

    /* ------------------------------------------------------------------ *
     * RSA (PKCS#1 v1.5) signatures
     * ------------------------------------------------------------------ */

    var SHA1_DIGESTINFO = hexToStr("3021300906052b0e03021a05000414");
    var SHA256_DIGESTINFO = hexToStr("3031300d060960864801650304020105000420");

    function rsaSize(key) {
        var bits = key.bits || key.n.toString(2).length;
        return Math.ceil(bits / 8);
    }

    function rsaPrivate(key, value) {
        if (key.p && key.q) {
            // Chinese Remainder Theorem: about four times faster than a plain
            // modPow with the full private exponent.
            var dp = mod(key.d, key.p - 1n);
            var dq = mod(key.d, key.q - 1n);
            var qInv = modInverse(key.q, key.p);
            var s1 = modPow(value, dp, key.p);
            var s2 = modPow(value, dq, key.q);
            var h = mod(qInv * (s1 - s2), key.p);
            return s2 + h * key.q;
        }
        return modPow(value, key.d, key.n);
    }

    function rsaSign(key, algorithm, data) {
        var digest;
        var prefix;
        if (algorithm === "ssh-rsa") {
            digest = sha1(data);
            prefix = SHA1_DIGESTINFO;
        } else if (algorithm === "rsa-sha2-256") {
            digest = sha256(data);
            prefix = SHA256_DIGESTINFO;
        } else {
            throw keyError("UNSUPPORTED_KEY", "不支持的 RSA 签名算法: " + algorithm);
        }
        var size = rsaSize(key);
        var t = prefix + digest;
        if (t.length > size - 11) {
            throw keyError("CORRUPT", "RSA 密钥长度不足以签名");
        }
        var em = "\x00\x01" + new Array(size - t.length - 2).join("\xff") + "\x00" + t;
        var signature = rsaPrivate(key, bytesToBigInt(em));
        return bigIntToBytes(signature, size);
    }

    /* ------------------------------------------------------------------ *
     * DER / PEM parsing
     * ------------------------------------------------------------------ */

    function derNode(der, pos) {
        if (pos + 2 > der.length) {
            throw keyError("CORRUPT", "私钥 DER 结构不完整");
        }
        var tag = der.charCodeAt(pos) & 0xff;
        var first = der.charCodeAt(pos + 1) & 0xff;
        var offset = pos + 2;
        var length;
        if (first < 0x80) {
            length = first;
        } else {
            var count = first & 0x7f;
            if (count === 0 || count > 4) {
                throw keyError("CORRUPT", "私钥 DER 长度字段无效");
            }
            length = 0;
            for (var i = 0; i < count; i++) {
                if (offset + i >= der.length) {
                    throw keyError("CORRUPT", "私钥 DER 长度字段不完整");
                }
                length = (length << 8) | (der.charCodeAt(offset + i) & 0xff);
            }
            offset += count;
        }
        if (offset + length > der.length) {
            throw keyError("CORRUPT", "私钥 DER 数据被截断");
        }
        return {tag: tag, content: der.substring(offset, offset + length), next: offset + length};
    }

    function derChildren(content) {
        var items = [];
        var pos = 0;
        while (pos < content.length) {
            var node = derNode(content, pos);
            items.push(node);
            pos = node.next;
        }
        return items;
    }

    function derInteger(node) {
        if (node.tag !== 0x02) {
            throw keyError("CORRUPT", "私钥 DER 整数格式无效");
        }
        return bytesToBigInt(node.content);
    }

    var OID_RSA = "2a864886f70d010101";
    var OID_EC = "2a8648ce3d0201";
    var OID_ED25519 = "2b6570";

    function parsePkcs1(der) {
        var root = derNode(der, 0);
        if (root.tag !== 0x30) {
            throw keyError("CORRUPT", "RSA 私钥格式无效");
        }
        var items = derChildren(root.content);
        if (items.length < 9) {
            throw keyError("CORRUPT", "RSA 私钥缺少参数");
        }
        var version = derInteger(items[0]);
        if (version !== 0n) {
            throw keyError("UNSUPPORTED_KEY", "不支持的 RSA 私钥版本");
        }
        return {
            n: derInteger(items[1]),
            e: derInteger(items[2]),
            d: derInteger(items[3]),
            p: derInteger(items[4]),
            q: derInteger(items[5])
        };
    }

    function parsePkcs8(der) {
        var root = derNode(der, 0);
        if (root.tag !== 0x30) {
            throw keyError("CORRUPT", "PKCS#8 私钥格式无效");
        }
        var items = derChildren(root.content);
        if (items.length < 3 || items[1].tag !== 0x30 || items[2].tag !== 0x04) {
            throw keyError("CORRUPT", "PKCS#8 私钥结构无效");
        }
        var algorithm = derChildren(items[1].content);
        var oid = algorithm.length ? hex(algorithm[0].content) : "";
        var inner = items[2].content;
        if (oid === OID_RSA) {
            return parsePkcs1(inner);
        }
        if (oid === OID_ED25519) {
            var node = derNode(inner, 0);
            if (node.tag !== 0x04 || node.content.length !== 32) {
                throw keyError("CORRUPT", "Ed25519 私钥数据无效");
            }
            return {seed: node.content};
        }
        if (oid === OID_EC) {
            throw keyError("ECDSA_KEY", "暂不支持 ECDSA 密钥，请使用 Ed25519 或 RSA 私钥");
        }
        throw keyError("UNSUPPORTED_KEY", "不支持的私钥算法");
    }

    function newReader(bytes) {
        return {bytes: bytes, pos: 0};
    }

    function readRaw(reader, count) {
        if (reader.pos + count > reader.bytes.length) {
            throw keyError("CORRUPT", "私钥数据被截断");
        }
        var value = reader.bytes.substring(reader.pos, reader.pos + count);
        reader.pos += count;
        return value;
    }

    function readUint32(reader) {
        var raw = readRaw(reader, 4);
        return ((raw.charCodeAt(0) << 24) | (raw.charCodeAt(1) << 16) |
            (raw.charCodeAt(2) << 8) | raw.charCodeAt(3)) >>> 0;
    }

    function readString(reader) {
        return readRaw(reader, readUint32(reader));
    }

    function readMpint(reader) {
        return bytesToBigInt(readString(reader));
    }

    function parseOpenSSH(bytes) {
        var reader = newReader(bytes);
        var magic = "openssh-key-v1\u0000";
        if (readRaw(reader, magic.length) !== magic) {
            throw keyError("CORRUPT", "不是有效的 OpenSSH 私钥");
        }
        var cipher = readString(reader);
        readString(reader); // kdf name
        readString(reader); // kdf options
        var keyCount = readUint32(reader);
        var publicBlob = readString(reader);
        var privateBlob = readString(reader);
        if (cipher !== "none") {
            throw keyError("PASSPHRASE", "私钥已加密（" + cipher + "）");
        }
        if (keyCount !== 1) {
            throw keyError("UNSUPPORTED_KEY", "私钥文件包含多个密钥");
        }
        var body = newReader(privateBlob);
        var check1 = readUint32(body);
        var check2 = readUint32(body);
        if (check1 !== check2) {
            throw keyError("PASSPHRASE", "私钥已加密");
        }
        var type = readString(body);
        if (type === "ssh-ed25519") {
            var publicKey = readString(body);
            var secret = readString(body);
            if (publicKey.length !== 32 || secret.length !== 64) {
                throw keyError("CORRUPT", "Ed25519 私钥数据无效");
            }
            if (secret.substring(32) !== publicKey) {
                throw keyError("CORRUPT", "Ed25519 私钥数据不一致");
            }
            var edPublicBlob = packString("ssh-ed25519") + packString(publicKey);
            if (publicBlob !== edPublicBlob) {
                throw keyError("MISMATCH", "私钥与公钥数据不一致");
            }
            return {type: type, seed: secret.substring(0, 32)};
        }
        if (type === "ssh-rsa") {
            var key = {
                type: type,
                n: readMpint(body),
                e: readMpint(body),
                d: readMpint(body),
                iqmp: readMpint(body),
                p: readMpint(body),
                q: readMpint(body)
            };
            var rsaPublicBlob = packString("ssh-rsa") + packString(mpint(key.e)) + packString(mpint(key.n));
            if (publicBlob !== rsaPublicBlob) {
                throw keyError("MISMATCH", "私钥与公钥数据不一致");
            }
            return key;
        }
        if (type === "ssh-dss") {
            throw keyError("UNSUPPORTED_KEY", "暂不支持 DSA 密钥，请使用 Ed25519 或 RSA");
        }
        if (type.indexOf("ecdsa-sha2-") === 0) {
            throw keyError("ECDSA_KEY", "暂不支持 ECDSA 密钥，请使用 Ed25519 或 RSA");
        }
        throw keyError("UNSUPPORTED_KEY", "不支持的私钥类型: " + type);
    }

    function parsePrivateKey(text) {
        var source = String(text || "");
        if (!source.trim()) {
            throw keyError("EMPTY", "请选择或粘贴私钥");
        }
        if (/Proc-Type:\s*4,\s*ENCRYPTED/i.test(source)) {
            throw keyError("PASSPHRASE", "私钥已加密（传统 PEM 加密格式）");
        }
        var block = /-----BEGIN ([A-Z0-9 ]+)-----([\s\S]*?)-----END \1-----/.exec(source);
        if (!block) {
            if (/^\s*(ssh-(rsa|ed25519|dss)|ecdsa-sha2-[a-z0-9]+)\s+AAAA/.test(source)) {
                throw keyError("PUBLIC_KEY", "这是公钥，请选择对应的私钥文件（不带 .pub 后缀）");
            }
            throw keyError("UNSUPPORTED_KEY",
                "无法识别的私钥格式，请使用 OpenSSH 或 PEM 私钥（-----BEGIN ... PRIVATE KEY-----）");
        }
        var label = block[1];
        var der = bytesToStr(b64decode(block[2]));
        if (label === "OPENSSH PRIVATE KEY") {
            return buildKey(parseOpenSSH(der));
        }
        if (label === "RSA PRIVATE KEY") {
            return buildKey(parsePkcs1(der));
        }
        if (label === "PRIVATE KEY") {
            return buildKey(parsePkcs8(der));
        }
        if (label === "ENCRYPTED PRIVATE KEY") {
            throw keyError("PASSPHRASE", "私钥已加密（PKCS#8 加密格式）");
        }
        if (label === "EC PRIVATE KEY") {
            throw keyError("ECDSA_KEY", "暂不支持 ECDSA 密钥，请使用 Ed25519 或 RSA");
        }
        throw keyError("UNSUPPORTED_KEY", "不支持的私钥类型: " + label);
    }

    /* ------------------------------------------------------------------ *
     * Key objects and SSH userauth packet
     * ------------------------------------------------------------------ */

    function buildKey(parsed) {
        var key;
        if (parsed.seed) {
            var publicKey = edPublicKey(parsed.seed);
            key = {
                type: "ssh-ed25519",
                name: "Ed25519",
                algorithms: ["ssh-ed25519"],
                publicBlob: packString("ssh-ed25519") + packString(publicKey),
                bits: 256
            };
            key.sign = function (algorithm, data) {
                if (algorithm !== "ssh-ed25519") {
                    throw keyError("UNSUPPORTED_KEY", "Ed25519 密钥不支持算法 " + algorithm);
                }
                return edSign(parsed.seed, data);
            };
        } else {
            if (!parsed.n || !parsed.e || !parsed.d) {
                throw keyError("CORRUPT", "RSA 私钥缺少参数");
            }
            key = {
                type: "ssh-rsa",
                name: "RSA",
                algorithms: ["rsa-sha2-256", "ssh-rsa"],
                publicBlob: packString("ssh-rsa") + packString(mpint(parsed.e)) + packString(mpint(parsed.n)),
                bits: parsed.n.toString(2).length
            };
            key.sign = function (algorithm, data) {
                return rsaSign(parsed, algorithm, data);
            };
        }
        key.fingerprint = function () {
            return "SHA256:" + b64encode(strToBytes(sha256(key.publicBlob))).replace(/=+$/, "");
        };
        return key;
    }

    // Builds a signed SSH_MSG_USERAUTH_REQUEST for "publickey".
    //   opts.username  SSH login name
    //   opts.sessionId SSH session identifier (kex H), binary string
    //   opts.key       object returned by parsePrivateKey
    //   opts.algorithm one of key.algorithms
    function buildUserAuthRequest(opts) {
        var key = opts.key;
        if (!key || typeof key.sign !== "function") {
            throw keyError("CORRUPT", "未加载私钥");
        }
        if (!opts.sessionId) {
            throw keyError("SESSION", "SSH 会话尚未完成密钥交换");
        }
        var algorithm = opts.algorithm || key.algorithms[0];
        var payload = "\x32" + packString(opts.username) + packString("ssh-connection") +
            packString("publickey") + "\x01" + packString(algorithm) + packString(key.publicBlob);
        var signed = packString(opts.sessionId) + payload;
        var signature = key.sign(algorithm, signed);
        var signatureBlob = packString(algorithm) + packString(signature);
        return payload + packString(signatureBlob);
    }

    return {
        parsePrivateKey: parsePrivateKey,
        buildUserAuthRequest: buildUserAuthRequest,
        // Exposed for the Node.js regression tests.
        internals: {
            sha1: sha1,
            sha256: sha256,
            sha512: sha512,
            edSign: edSign,
            edPublicKey: edPublicKey,
            hex: hex,
            hexToStr: hexToStr,
            packString: packString,
            mpint: mpint,
            b64encode: b64encode,
            b64decode: b64decode
        }
    };
});
