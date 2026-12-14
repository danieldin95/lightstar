// WebSSH private key login: parser and signature regression checks.
//
// Runs without a browser or an SSH server: it verifies the Ed25519/RSA
// primitives against Node's OpenSSL implementation, checks the key parsers
// against ssh-keygen output when available, and parses the generated
// SSH_MSG_USERAUTH_REQUEST packet with an independent implementation.
//
// Node.js 20+; ssh-keygen is optional (OpenSSH/PEM format checks are skipped).
import {spawn} from "node:child_process";
import {createRequire} from "node:module";
import {mkdtemp, readFile, rm} from "node:fs/promises";
import {tmpdir} from "node:os";
import {dirname, join, resolve} from "node:path";
import {fileURLToPath} from "node:url";
import {createHash, createPublicKey, generateKeyPairSync, sign, verify} from "node:crypto";

const root = resolve(dirname(fileURLToPath(import.meta.url)), "..");
const staticDir = join(root, "pkg/http/static/sshy");
const require = createRequire(import.meta.url);
const K = require(join(staticDir, "js/ls-sshkey.js"));

const latin1 = (buffer) => Buffer.from(buffer).toString("latin1");
const b64url = (buffer) => Buffer.from(buffer).toString("base64url");
const sessionId = latin1(Buffer.from("00112233445566778899aabbccddeeff"));
const message = latin1(Buffer.from("ssh userauth signature payload\x00\x01\xfe\xff", "latin1"));

let failures = 0;
let checks = 0;
const ok = (name, condition, detail) => {
    checks += 1;
    if (condition) {
        return;
    }
    failures += 1;
    console.log(`FAIL ${name}${detail === undefined ? "" : `: ${detail}`}`);
};

function equal(name, actual, expected) {
    ok(name, actual === expected, `expected ${JSON.stringify(expected)}, got ${JSON.stringify(actual)}`);
}

function expectCode(name, fn, code) {
    try {
        fn();
        ok(name, false, "no error thrown");
    } catch (error) {
        equal(name, error.code || error.message, code);
    }
}

function load(path) {
    return readFile(path, "utf8");
}

// --- SHA-1 / SHA-256 / SHA-512 -------------------------------------------------
{
    const hash = (name, data) => createHash(name).update(Buffer.from(data, "latin1")).digest("hex");
    const cases = ["", "abc", "a".repeat(1000), "\u00e4\u00f6\u00fc\u4f60\u597d"];
    for (const value of cases) {
        const binary = latin1(Buffer.from(value, "utf8"));
        equal(`sha1(${value.slice(0, 8)})`, K.internals.hex(K.internals.sha1(binary)), hash("sha1", binary));
        equal(`sha256(${value.slice(0, 8)})`, K.internals.hex(K.internals.sha256(binary)), hash("sha256", binary));
        equal(`sha512(${value.slice(0, 8)})`, K.internals.hex(K.internals.sha512(binary)), hash("sha512", binary));
    }
}

// --- Ed25519 (RFC 8032 section 7.1 test vectors) --------------------------------
{
    const vectors = [
        {
            seed: "9d61b19deffd5a60ba844af492ec2cc44449c5697b326919703bac031cae7f60",
            public: "d75a980182b10ab7d54bfed3c964073a0ee172f3daa62325af021a68f707511a",
            message: "",
            signature: "e5564300c360ac729086e2cc806e828a84877f1eb8e5d974d873e065224901555fb8821590a33bacc61e39701cf9b46bd25bf5f0595bbe24655141438e7a100b",
        },
        {
            seed: "4ccd089b28ff96da9db6c346ec114e0f5b8a319f35aba624da8cf6ed4fb8a6fb",
            public: "3d4017c3e843895a92b70aa74d1b7ebc9c982ccf2ec4968cc0cd55f12af4660c",
            message: "72",
            signature: "92a009a9f0d4cab8720e820b5f642540a2b27b5416503f8fb3762223ebdb69da085ac1e43e15996e458f3613d0f11d8c387b2eaeb4302aeeb00d291612bb0c00",
        },
        {
            seed: "c5aa8df43f9f837bedb7442f31dcb7b166d38535076f094b85ce3a2e0b4458f7",
            public: "fc51cd8e6218a1a38da47ed00230f0580816ed13ba3303ac5deb911548908025",
            message: "af82",
            signature: "6291d657deec24024827e69c3abe01a30ce548a284743a445e3680d7db5ac3ac18ff9b538d16f290ae67f760984dc6594a7c15e9716ed28dc027beceea1ec40a",
        },
    ];
    for (const vector of vectors) {
        const seed = latin1(Buffer.from(vector.seed, "hex"));
        const data = latin1(Buffer.from(vector.message, "hex"));
        equal("ed25519 public key", K.internals.hex(K.internals.edPublicKey(seed)), vector.public);
        equal("ed25519 signature", K.internals.hex(K.internals.edSign(seed, data)), vector.signature);
    }
}

// --- Key parsing ---------------------------------------------------------------
function publicBlobFields(blob) {
    const buffer = Buffer.from(blob, "latin1");
    let pos = 0;
    const u32 = () => {
        const value = buffer.readUInt32BE(pos);
        pos += 4;
        return value;
    };
    const str = () => {
        const length = u32();
        const value = buffer.subarray(pos, pos + length);
        pos += length;
        return value;
    };
    const type = str().toString();
    const out = {type};
    if (type === "ssh-rsa") {
        out.e = str();
        out.n = str();
    } else {
        out.raw = str();
    }
    ok("public blob fully consumed", pos === buffer.length, `${pos}/${buffer.length}`);
    return out;
}

function rsaPublicKey(fields) {
    return createPublicKey({key: {kty: "RSA", n: b64url(fields.n), e: b64url(fields.e)}, format: "jwk"});
}

function ed25519PublicKey(raw) {
    return createPublicKey({
        key: Buffer.concat([Buffer.from("302a300506032b6570032100", "hex"), Buffer.from(raw, "latin1")]),
        format: "der",
        type: "spki",
    });
}

function packetFields(packet) {
    const buffer = Buffer.from(packet, "latin1");
    let pos = 0;
    const byte = () => buffer[pos++];
    const u32 = () => {
        const value = buffer.readUInt32BE(pos);
        pos += 4;
        return value;
    };
    const str = () => {
        const length = u32();
        const value = buffer.subarray(pos, pos + length);
        pos += length;
        return value;
    };
    const fields = {
        type: byte(),
        user: str().toString(),
        service: str().toString(),
        method: str().toString(),
        signed: byte(),
        algorithm: str().toString(),
        publicBlob: str(),
    };
    fields.signedLength = pos;
    const signatureBlob = str();
    fields.consumed = pos === buffer.length;
    let offset = 0;
    const sigU32 = () => {
        const value = signatureBlob.readUInt32BE(offset);
        offset += 4;
        return value;
    };
    const algorithmLength = sigU32();
    fields.signatureAlgorithm = signatureBlob.subarray(offset, offset + algorithmLength).toString();
    offset += algorithmLength;
    const signatureLength = sigU32();
    fields.signature = signatureBlob.subarray(offset, offset + signatureLength);
    fields.buffer = buffer;
    return fields;
}

function checkRequest(label, key, publicKey) {
    const packet = K.buildUserAuthRequest({
        username: "ubuntu",
        sessionId,
        key,
        algorithm: key.algorithms[0],
    });
    const fields = packetFields(packet);
    equal(`${label}: message type`, fields.type, 50);
    equal(`${label}: user`, fields.user, "ubuntu");
    equal(`${label}: service`, fields.service, "ssh-connection");
    equal(`${label}: method`, fields.method, "publickey");
    equal(`${label}: signature flag`, fields.signed, 1);
    equal(`${label}: algorithm`, fields.algorithm, key.algorithms[0]);
    equal(`${label}: key blob`, fields.publicBlob.toString("latin1"), key.publicBlob);
    equal(`${label}: signature algorithm`, fields.signatureAlgorithm, key.algorithms[0]);
    ok(`${label}: packet fully consumed`, fields.consumed);
    const signed = Buffer.concat([
        Buffer.from([0, 0, 0, sessionId.length]),
        Buffer.from(sessionId, "latin1"),
        fields.buffer.subarray(0, fields.signedLength),
    ]);
    const hash = key.algorithms[0] === "ssh-rsa" ? "sha1"
        : key.algorithms[0] === "rsa-sha2-256" ? "sha256" : null;
    ok(`${label}: request signature verifies`,
        verify(hash, signed, publicKey, fields.signature));
}

// RSA: PKCS#1 and PKCS#8 PEM, signatures must match Node/OpenSSL byte for byte.
{
    const {privateKey} = generateKeyPairSync("rsa", {modulusLength: 2048});
    const variants = {
        "pkcs#1": privateKey.export({type: "pkcs1", format: "pem"}).toString(),
        "pkcs#8": privateKey.export({type: "pkcs8", format: "pem"}).toString(),
    };
    let referenceBlob = "";
    for (const [label, pem] of Object.entries(variants)) {
        const key = K.parsePrivateKey(pem);
        equal(`${label}: type`, key.type, "ssh-rsa");
        ok(`${label}: fingerprint`, /^SHA256:[A-Za-z0-9+/]{43}$/.test(key.fingerprint()), key.fingerprint());
        if (referenceBlob) {
            equal(`${label}: same public blob as pkcs#1`, key.publicBlob, referenceBlob);
        }
        referenceBlob = key.publicBlob;
        const fields = publicBlobFields(key.publicBlob);
        equal(`${label}: public blob type`, fields.type, "ssh-rsa");
        const publicKey = rsaPublicKey(fields);
        for (const [algorithm, hash] of [["rsa-sha2-256", "sha256"], ["ssh-rsa", "sha1"]]) {
            const signature = Buffer.from(key.sign(algorithm, message), "latin1");
            const expected = sign(hash, Buffer.from(message, "latin1"), privateKey);
            ok(`${label}: ${algorithm} matches OpenSSL`, signature.equals(expected));
            ok(`${label}: ${algorithm} verifies`, verify(hash, Buffer.from(message, "latin1"), publicKey, signature));
        }
        checkRequest(`${label} userauth`, key, publicKey);
    }
    // The public blob must only depend on the public part: compare with JWK.
    const jwk = privateKey.export({format: "jwk"});
    const derived = rsaPublicKey(publicBlobFields(referenceBlob)).export({format: "jwk"});
    equal("rsa public blob modulus", derived.n, jwk.n);
    equal("rsa public blob exponent", derived.e, jwk.e);
}

// Ed25519 PKCS#8 (the format openssl and `ssh-keygen -m PKCS8` write).
{
    const {privateKey} = generateKeyPairSync("ed25519");
    const key = K.parsePrivateKey(privateKey.export({type: "pkcs8", format: "pem"}).toString());
    equal("pkcs#8 ed25519 type", key.type, "ssh-ed25519");
    const raw = latin1(Buffer.from(privateKey.export({format: "jwk"}).x, "base64url"));
    const publicKey = ed25519PublicKey(raw);
    const signature = Buffer.from(key.sign("ssh-ed25519", message), "latin1");
    ok("pkcs#8 ed25519 signature verifies", verify(null, Buffer.from(message, "latin1"), publicKey, signature));
    checkRequest("pkcs#8 ed25519 userauth", key, publicKey);
}

// OpenSSH key files: parse with ssh-keygen when it is installed.
const sshKeygen = await new Promise((done) => {
    const probe = spawn("ssh-keygen", ["-?"], {stdio: "ignore"});
    probe.on("error", () => done(false));
    probe.on("exit", () => done(true));
});
if (sshKeygen) {
    const work = await mkdtemp(join(tmpdir(), "lightstar-sshy-"));
    try {
        const gen = (args) => new Promise((done, fail) => {
            const child = spawn("ssh-keygen", ["-q", ...args], {stdio: ["ignore", "ignore", "pipe"]});
            let stderr = "";
            child.stderr.on("data", (chunk) => stderr += chunk);
            child.on("error", fail);
            child.on("exit", (code) => code === 0 ? done() : fail(new Error(`ssh-keygen: ${stderr}`)));
        });
        for (const [label, file, type] of [
            ["openssh ed25519", "id_ed25519", "ed25519"],
            ["openssh rsa", "id_rsa", "rsa"],
        ]) {
            await gen(["-t", type, ...(type === "rsa" ? ["-b", "3072"] : []), "-N", "", "-f", join(work, file)]);
            const key = K.parsePrivateKey(await load(join(work, file)));
            const published = (await load(join(work, `${file}.pub`))).trim().split(/\s+/);
            const expectedBlob = Buffer.from(published[1], "base64").toString("latin1");
            equal(`${label}: type`, key.type, type === "rsa" ? "ssh-rsa" : "ssh-ed25519");
            equal(`${label}: public blob matches .pub`, key.publicBlob, expectedBlob);
            const fields = publicBlobFields(expectedBlob);
            const publicKey = type === "rsa" ? rsaPublicKey(fields) : ed25519PublicKey(fields.raw);
            const signature = Buffer.from(key.sign(key.algorithms[0], message), "latin1");
            const hash = type === "rsa" ? "sha256" : null;
            ok(`${label}: signature verifies`, verify(hash, Buffer.from(message, "latin1"), publicKey, signature));
            checkRequest(`${label} userauth`, key, publicKey);
        }
        // Passphrase protected and ECDSA keys are rejected with a stable code.
        await gen(["-t", "ed25519", "-N", "secret", "-f", join(work, "id_enc")]);
        const encrypted = await load(join(work, "id_enc"));
        expectCode("encrypted openssh key", () => K.parsePrivateKey(encrypted), "PASSPHRASE");
        await gen(["-t", "ecdsa", "-b", "256", "-N", "", "-f", join(work, "id_ecdsa")]);
        const ecdsa = await load(join(work, "id_ecdsa"));
        expectCode("ecdsa key", () => K.parsePrivateKey(ecdsa), "ECDSA_KEY");
    } finally {
        await rm(work, {recursive: true, force: true});
    }
} else {
    console.log("SKIP OpenSSH key format checks (ssh-keygen not installed)");
}

// --- Rejections ----------------------------------------------------------------
expectCode("empty input", () => K.parsePrivateKey("   "), "EMPTY");
expectCode("public key text", () => K.parsePrivateKey("ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAI test@host"), "PUBLIC_KEY");
expectCode("unknown text", () => K.parsePrivateKey("hello world"), "UNSUPPORTED_KEY");
expectCode("broken base64", () => K.parsePrivateKey("-----BEGIN OPENSSH PRIVATE KEY-----\n!!!!!!!!\n-----END OPENSSH PRIVATE KEY-----"), "CORRUPT");
expectCode("encrypted pkcs#8", () => K.parsePrivateKey("-----BEGIN ENCRYPTED PRIVATE KEY-----\nAAAA\n-----END ENCRYPTED PRIVATE KEY-----"), "PASSPHRASE");
expectCode("missing session id", () => K.buildUserAuthRequest({username: "u", sessionId: "", key: {
    algorithms: ["ssh-ed25519"], publicBlob: "", sign: () => "",
}}), "SESSION");

// --- Static wiring -------------------------------------------------------------
{
    const page = await load(join(staticDir, "index.html"));
    for (const asset of ["js/ls-sshkey.js", "js/ls-authkey.js", "css/ls-login.css"]) {
        ok(`index.html loads ${asset}`, page.includes(asset), asset);
    }
    ok("index.html loads the scripts in order",
        page.indexOf("combinedJS.comb.js") < page.indexOf("ls-sshkey.js") &&
        page.indexOf("ls-sshkey.js") < page.indexOf("ls-authkey.js"));
    ok("index.html defers scripts", (page.match(/defer/g) || []).length >= 4);
    ok("index.html brands PolarStar when node is set",
        page.includes("PolarStar WebSSH") && page.includes("polarstar-favicon.svg") &&
        page.includes("/static/images/favicon.svg"));
    const keyModule = await load(join(staticDir, "js/ls-sshkey.js"));
    ok("key module exposes the parser", /parsePrivateKey/.test(keyModule) && /buildUserAuthRequest/.test(keyModule));
    const ui = await load(join(staticDir, "js/ls-authkey.js"));
    ok("login card offers both methods", /data-method="password"/.test(ui) && /data-method="key"/.test(ui));
    ok("login card uses the PolarStar brand for manager consoles",
        ui.includes("PolarStar WebSSH") && ui.includes('get("node")'));
}

console.log(failures === 0 ? `PASS ${checks} checks` : `${failures} of ${checks} checks failed`);
process.exit(failures === 0 ? 0 : 1);
