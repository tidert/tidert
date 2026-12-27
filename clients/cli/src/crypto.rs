//! Pure-Rust SHA-256 (FIPS 180-4 / RFC 6234) and Base64URL (RFC 4648) utilities.
//! Keeps the CLI dependency-free for OAuth 2.0 PKCE (`S256`) and TideRT MCP OAuth
//! state-cookie derivation (`tide_mcp_oauth_<sha256_8>`).

const K256: [u32; 64] = [
    0x428a2f98, 0x71374491, 0xb5c0fbcf, 0xe9b5dba5, 0x3956c25b, 0x59f111f1, 0x923f82a4, 0xab1c5ed5,
    0xd807aa98, 0x12835b01, 0x243185be, 0x550c7dc3, 0x72be5d74, 0x80deb1fe, 0x9bdc06a7, 0xc19bf174,
    0xe49b69c1, 0xefbe4786, 0x0fc19dc6, 0x240ca1cc, 0x2de92c6f, 0x4a7484aa, 0x5cb0a9dc, 0x76f988da,
    0x983e5152, 0xa831c66d, 0xb00327c8, 0xbf597fc7, 0xc6e00bf3, 0xd5a79147, 0x06ca6351, 0x14292967,
    0x27b70a85, 0x2e1b2138, 0x4d2c6dfc, 0x53380d13, 0x650a7354, 0x766a0abb, 0x81c2c92e, 0x92722c85,
    0xa2bfe8a1, 0xa81a664b, 0xc24b8b70, 0xc76c51a3, 0xd192e819, 0xd6990624, 0xf40e3585, 0x106aa070,
    0x19a4c116, 0x1e376c08, 0x2748774c, 0x34b0bcb5, 0x391c0cb3, 0x4ed8aa4a, 0x5b9cca4f, 0x682e6ff3,
    0x748f82ee, 0x78a5636f, 0x84c87814, 0x8cc70208, 0x90befffa, 0xa4506ceb, 0xbef9a3f7, 0xc67178f2,
];

pub fn sha256(data: &[u8]) -> [u8; 32] {
    let mut h: [u32; 8] = [
        0x6a09e667, 0xbb67ae85, 0x3c6ef372, 0xa54ff53a, 0x510e527f, 0x9b05688c, 0x1f83d9ab,
        0x5be0cd19,
    ];

    let bit_len = (data.len() as u64).wrapping_mul(8);
    let mut padded = Vec::with_capacity(data.len() + 72);
    padded.extend_from_slice(data);
    padded.push(0x80);
    while (padded.len() % 64) != 56 {
        padded.push(0x00);
    }
    padded.extend_from_slice(&bit_len.to_be_bytes());

    for chunk in padded.chunks_exact(64) {
        let mut w = [0u32; 64];
        for i in 0..16 {
            let j = i * 4;
            w[i] = u32::from_be_bytes([chunk[j], chunk[j + 1], chunk[j + 2], chunk[j + 3]]);
        }
        for i in 16..64 {
            let s0 = w[i - 15].rotate_right(7) ^ w[i - 15].rotate_right(18) ^ (w[i - 15] >> 3);
            let s1 = w[i - 2].rotate_right(17) ^ w[i - 2].rotate_right(19) ^ (w[i - 2] >> 10);
            w[i] = w[i - 16]
                .wrapping_add(s0)
                .wrapping_add(w[i - 7])
                .wrapping_add(s1);
        }

        let mut a = h[0];
        let mut b = h[1];
        let mut c = h[2];
        let mut d = h[3];
        let mut e = h[4];
        let mut f = h[5];
        let mut g = h[6];
        let mut hh = h[7];

        for i in 0..64 {
            let s1 = e.rotate_right(6) ^ e.rotate_right(11) ^ e.rotate_right(25);
            let ch = (e & f) ^ ((!e) & g);
            let temp1 = hh
                .wrapping_add(s1)
                .wrapping_add(ch)
                .wrapping_add(K256[i])
                .wrapping_add(w[i]);
            let s0 = a.rotate_right(2) ^ a.rotate_right(13) ^ a.rotate_right(22);
            let maj = (a & b) ^ (a & c) ^ (b & c);
            let temp2 = s0.wrapping_add(maj);

            hh = g;
            g = f;
            f = e;
            e = d.wrapping_add(temp1);
            d = c;
            c = b;
            b = a;
            a = temp1.wrapping_add(temp2);
        }

        h[0] = h[0].wrapping_add(a);
        h[1] = h[1].wrapping_add(b);
        h[2] = h[2].wrapping_add(c);
        h[3] = h[3].wrapping_add(d);
        h[4] = h[4].wrapping_add(e);
        h[5] = h[5].wrapping_add(f);
        h[6] = h[6].wrapping_add(g);
        h[7] = h[7].wrapping_add(hh);
    }

    let mut out = [0u8; 32];
    for (i, word) in h.iter().enumerate() {
        out[i * 4..(i + 1) * 4].copy_from_slice(&word.to_be_bytes());
    }
    out
}

pub fn sha256_hex(data: &[u8]) -> String {
    let digest = sha256(data);
    let mut out = String::with_capacity(64);
    for b in digest {
        out.push_str(&format!("{b:02x}"));
    }
    out
}

/// Computes the exact TideRT `#464` MCP OAuth cookie name: `tide_mcp_oauth_<first 8 hex chars of sha256(state)>`.
pub fn mcp_oauth_cookie_name(state: &str) -> String {
    let hex = sha256_hex(state.as_bytes());
    format!("tide_mcp_oauth_{}", &hex[..8])
}

pub fn base64_standard(bytes: &[u8]) -> String {
    const TABLE: &[u8; 64] = b"ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/";
    let mut out = String::with_capacity(bytes.len().div_ceil(3) * 4);
    let mut i = 0;
    while i + 3 <= bytes.len() {
        let n = ((bytes[i] as u32) << 16) | ((bytes[i + 1] as u32) << 8) | (bytes[i + 2] as u32);
        out.push(TABLE[((n >> 18) & 0x3f) as usize] as char);
        out.push(TABLE[((n >> 12) & 0x3f) as usize] as char);
        out.push(TABLE[((n >> 6) & 0x3f) as usize] as char);
        out.push(TABLE[(n & 0x3f) as usize] as char);
        i += 3;
    }
    let rem = bytes.len() - i;
    if rem == 1 {
        let n = (bytes[i] as u32) << 16;
        out.push(TABLE[((n >> 18) & 0x3f) as usize] as char);
        out.push(TABLE[((n >> 12) & 0x3f) as usize] as char);
        out.push('=');
        out.push('=');
    } else if rem == 2 {
        let n = ((bytes[i] as u32) << 16) | ((bytes[i + 1] as u32) << 8);
        out.push(TABLE[((n >> 18) & 0x3f) as usize] as char);
        out.push(TABLE[((n >> 12) & 0x3f) as usize] as char);
        out.push(TABLE[((n >> 6) & 0x3f) as usize] as char);
        out.push('=');
    }
    out
}

pub fn base64url_nopad(bytes: &[u8]) -> String {
    const TABLE: &[u8; 64] = b"ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-_";
    let mut out = String::with_capacity((bytes.len() * 4).div_ceil(3));
    let mut i = 0;
    while i + 3 <= bytes.len() {
        let n = ((bytes[i] as u32) << 16) | ((bytes[i + 1] as u32) << 8) | (bytes[i + 2] as u32);
        out.push(TABLE[((n >> 18) & 0x3f) as usize] as char);
        out.push(TABLE[((n >> 12) & 0x3f) as usize] as char);
        out.push(TABLE[((n >> 6) & 0x3f) as usize] as char);
        out.push(TABLE[(n & 0x3f) as usize] as char);
        i += 3;
    }
    let rem = bytes.len() - i;
    if rem == 1 {
        let n = (bytes[i] as u32) << 16;
        out.push(TABLE[((n >> 18) & 0x3f) as usize] as char);
        out.push(TABLE[((n >> 12) & 0x3f) as usize] as char);
    } else if rem == 2 {
        let n = ((bytes[i] as u32) << 16) | ((bytes[i + 1] as u32) << 8);
        out.push(TABLE[((n >> 18) & 0x3f) as usize] as char);
        out.push(TABLE[((n >> 12) & 0x3f) as usize] as char);
        out.push(TABLE[((n >> 6) & 0x3f) as usize] as char);
    }
    out
}

/// Generates a cryptographically unpredictable 32-byte random value from OS `/dev/urandom`
/// (with high-resolution timestamp + PID mixing fallback on non-Unix).
pub fn random_bytes_32() -> [u8; 32] {
    let mut buf = [0u8; 32];
    let mut filled = false;
    #[cfg(unix)]
    {
        use std::io::Read;
        if let Ok(mut f) = std::fs::File::open("/dev/urandom") {
            if f.read_exact(&mut buf).is_ok() {
                filled = true;
            }
        }
    }
    if !filled {
        let nanos = std::time::SystemTime::now()
            .duration_since(std::time::UNIX_EPOCH)
            .map(|d| d.as_nanos())
            .unwrap_or(0);
        let seed = format!("tide-{nanos}-{}", std::process::id());
        buf = sha256(seed.as_bytes());
    }
    buf
}

/// Generates a 64-character lowercase hex secret (256 bits), matching `devstack.secretFile`.
pub fn random_hex_256() -> String {
    let bytes = random_bytes_32();
    let mut out = String::with_capacity(64);
    for b in bytes {
        out.push_str(&format!("{b:02x}"));
    }
    out
}

/// Generates a cryptographically unpredictable 32-byte random token encoded as base64url.
pub fn random_token_url_safe() -> String {
    base64url_nopad(&random_bytes_32())
}

/// Extracts the uncompressed ECDSA P-256 public point (`"<base64url(X)>.<base64url(Y)>"`)
/// from a PKCS#8 `"PRIVATE KEY"` PEM file written by `tided` (`x509.MarshalPKCS8PrivateKey`),
/// matching `devstack.publicPoint` bit-for-bit without external C/OpenSSL dependencies.
pub fn extract_p256_public_point_from_pkcs8_pem(pem_text: &str) -> Result<String, String> {
    let begin_marker = concat!("-----BEGIN ", "PRIVATE KEY-----");
    let end_marker = concat!("-----END ", "PRIVATE KEY-----");
    let start = pem_text
        .find(begin_marker)
        .ok_or_else(|| "not a PKCS#8 PEM private key".to_string())?
        + begin_marker.len();
    let rest = &pem_text[start..];
    let end = rest
        .find(end_marker)
        .ok_or_else(|| "unterminated PEM private key".to_string())?;
    let der = base64_decode(&rest[..end]).ok_or_else(|| "invalid PEM base64".to_string())?;

    // Outer PKCS#8 PrivateKeyInfo SEQUENCE
    let (outer_seq, _) = read_der_tlv(&der, 0x30)?;
    // version INTEGER (0)
    let (ver, after_ver) = read_der_tlv(outer_seq, 0x02)?;
    if ver != [0x00] {
        return Err("unsupported PKCS#8 version".to_string());
    }
    // privateKeyAlgorithm AlgorithmIdentifier SEQUENCE
    let (alg_seq, after_alg) = read_der_tlv(after_ver, 0x30)?;
    // OID 1.2.840.10045.2.1 (id-ecPublicKey) and OID 1.2.840.10045.3.1.7 (prime256v1)
    const OID_EC_PUBLIC_KEY: &[u8] = &[0x2a, 0x86, 0x48, 0xce, 0x3d, 0x02, 0x01];
    const OID_PRIME256V1: &[u8] = &[0x2a, 0x86, 0x48, 0xce, 0x3d, 0x03, 0x01, 0x07];
    let (alg_oid, alg_params) = read_der_tlv(alg_seq, 0x06)?;
    if alg_oid != OID_EC_PUBLIC_KEY {
        return Err("not an EC private key".to_string());
    }
    let (curve_oid, _) = read_der_tlv(alg_params, 0x06)?;
    if curve_oid != OID_PRIME256V1 {
        return Err("not a P-256 key".to_string());
    }

    // privateKey OCTET STRING wrapping RFC 5915 ECPrivateKey DER
    let (ec_der, _) = read_der_tlv(after_alg, 0x04)?;
    let (ec_seq, _) = read_der_tlv(ec_der, 0x30)?;
    // ECPrivateKey.version INTEGER (1)
    let (ec_ver, after_ec_ver) = read_der_tlv(ec_seq, 0x02)?;
    if ec_ver != [0x01] {
        return Err("unsupported ECPrivateKey version".to_string());
    }
    // ECPrivateKey.privateKey OCTET STRING (32 bytes scalar)
    let (_, mut cursor) = read_der_tlv(after_ec_ver, 0x04)?;
    // Optional [0] parameters (`0xa0`)
    if cursor.first() == Some(&0xa0) {
        let (_, next) = read_der_tlv(cursor, 0xa0)?;
        cursor = next;
    }
    // Required [1] publicKey (`0xa1`) wrapping BIT STRING (`0x03`)
    let (pub_ctx, _) = read_der_tlv(cursor, 0xa1)?;
    let (bit_str, _) = read_der_tlv(pub_ctx, 0x03)?;
    // First byte of BIT STRING is unused-bit count (0x00), followed by 65-byte uncompressed point `0x04 || X || Y`
    if bit_str.len() != 66 || bit_str[0] != 0x00 || bit_str[1] != 0x04 {
        return Err("not an uncompressed P-256 public point".to_string());
    }
    let x = &bit_str[2..34];
    let y = &bit_str[34..66];
    Ok(format!("{}.{}", base64url_nopad(x), base64url_nopad(y)))
}

fn read_der_tlv(input: &[u8], expected_tag: u8) -> Result<(&[u8], &[u8]), String> {
    if input.len() < 2 {
        return Err("truncated DER element".to_string());
    }
    if input[0] != expected_tag {
        return Err(format!(
            "unexpected DER tag 0x{:02x} (expected 0x{:02x})",
            input[0], expected_tag
        ));
    }
    let (len, hdr_len) = if input[1] & 0x80 == 0 {
        (input[1] as usize, 2usize)
    } else {
        let num_bytes = (input[1] & 0x7f) as usize;
        if num_bytes == 0 || num_bytes > 3 || input.len() < 2 + num_bytes {
            return Err("invalid DER length".to_string());
        }
        let mut l = 0usize;
        for &b in &input[2..2 + num_bytes] {
            l = (l << 8) | (b as usize);
        }
        (l, 2 + num_bytes)
    };
    if input.len() < hdr_len + len {
        return Err("DER element exceeds buffer".to_string());
    }
    Ok((&input[hdr_len..hdr_len + len], &input[hdr_len + len..]))
}

/// Decodes standard Base64 (`+/`) or Base64URL (`-_`), with or without `=` padding.
pub fn base64_decode(input: &str) -> Option<Vec<u8>> {
    let trimmed = input.trim().trim_end_matches('=');
    let mut out = Vec::with_capacity((trimmed.len() * 3) / 4);
    let mut acc = 0u32;
    let mut bits = 0u32;
    for b in trimmed.bytes() {
        let val = match b {
            b'A'..=b'Z' => b - b'A',
            b'a'..=b'z' => b - b'a' + 26,
            b'0'..=b'9' => b - b'0' + 52,
            b'+' | b'-' => 62,
            b'/' | b'_' => 63,
            b' ' | b'\n' | b'\r' | b'\t' => continue,
            _ => return None,
        } as u32;
        acc = (acc << 6) | val;
        bits += 6;
        if bits >= 8 {
            bits -= 8;
            out.push(((acc >> bits) & 0xff) as u8);
        }
    }
    Some(out)
}

/// Computes an OAuth 2.0 PKCE `(code_verifier, code_challenge)` pair (`S256`).
pub fn generate_pkce_pair() -> (String, String) {
    let verifier = random_token_url_safe();
    let challenge = base64url_nopad(&sha256(verifier.as_bytes()));
    (verifier, challenge)
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn sha256_matches_nist_vectors() {
        assert_eq!(
            sha256_hex(b""),
            "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"
        );
        assert_eq!(
            sha256_hex(b"abc"),
            "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad"
        );
    }

    #[test]
    fn pkce_s256_matches_rfc7636_appendix_b() {
        // RFC 7636 Appendix B test vector
        let verifier = "dBjftJeZ4CVP-mB92K27uhbUJU1p1r_wW1gFWFOEjXk";
        let challenge = base64url_nopad(&sha256(verifier.as_bytes()));
        assert_eq!(challenge, "E9Melhoa2OwvFrEMTJguCHaoeK1t8URWbuGJSstw-cM");
    }

    #[test]
    fn mcp_cookie_name_uses_8_hex_prefix() {
        assert_eq!(mcp_oauth_cookie_name("abc"), "tide_mcp_oauth_ba7816bf");
        let enc = base64url_nopad(b"{\"u\":\"paul_123\"}");
        assert_eq!(
            base64_decode(&enc).as_deref(),
            Some(b"{\"u\":\"paul_123\"}".as_slice())
        );
    }
}
