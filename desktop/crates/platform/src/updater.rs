//! Updates through the signed release manifest.
//!
//! Every release's `manifest.json` is signed with the release key (cosign,
//! ECDSA P-256; `scripts/release-sign.sh`). The app embeds the public half,
//! checks the manifest's signature, and installs only a file whose SHA-256
//! the manifest names. Nothing outside a verified manifest is ever
//! installed.
//!
//! Phase 0 checks and verifies; installing on quit (msiexec on Windows,
//! replacing the AppImage or .app) arrives with the release jobs that publish
//! the desktop section.

use std::collections::BTreeMap;
use std::fmt;

use base64::engine::general_purpose::STANDARD;
use base64::Engine;
use p256::ecdsa::signature::Verifier;
use p256::ecdsa::{Signature, VerifyingKey};
use p256::pkcs8::DecodePublicKey;
use serde::Deserialize;
use sha2::{Digest, Sha256};

/// The release key's public half, the same file agents and Core trust.
pub const RELEASE_KEY: &str = include_str!("../../../../internal/releasekey/release-signing.pub");

/// A release manifest. Unknown sections are ignored.
#[derive(Debug, Clone, Default, PartialEq, Eq, Deserialize)]
#[serde(default)]
pub struct Manifest {
    pub version: String,
    pub desktop: Option<DesktopRelease>,
}

/// The desktop section: one file per platform key.
#[derive(Debug, Clone, Default, PartialEq, Eq, Deserialize)]
#[serde(default)]
pub struct DesktopRelease {
    pub files: BTreeMap<String, Asset>,
}

#[derive(Debug, Clone, Default, PartialEq, Eq, Deserialize)]
#[serde(default)]
pub struct Asset {
    pub name: String,
    pub url: String,
    /// Lowercase hex.
    pub sha256: String,
}

#[derive(Debug, PartialEq, Eq)]
pub enum UpdateError {
    BadKey,
    BadSignature,
    BadManifest(String),
    /// A downloaded file does not match the manifest.
    HashMismatch,
}

impl fmt::Display for UpdateError {
    fn fmt(&self, f: &mut fmt::Formatter<'_>) -> fmt::Result {
        match self {
            UpdateError::BadKey => f.write_str("the release key could not be read"),
            UpdateError::BadSignature => f.write_str("the release manifest's signature is not valid"),
            UpdateError::BadManifest(e) => write!(f, "the release manifest could not be read: {e}"),
            UpdateError::HashMismatch => f.write_str("the downloaded file does not match the release manifest"),
        }
    }
}

impl std::error::Error for UpdateError {}

/// Checks `manifest` against its base64 cosign signature with `key_pem`, and
/// only then reads it.
pub fn verify_manifest(manifest: &[u8], signature_b64: &str, key_pem: &str) -> Result<Manifest, UpdateError> {
    let key = VerifyingKey::from_public_key_pem(key_pem.trim()).map_err(|_| UpdateError::BadKey)?;
    let der = STANDARD.decode(signature_b64.trim()).map_err(|_| UpdateError::BadSignature)?;
    let signature = Signature::from_der(&der).map_err(|_| UpdateError::BadSignature)?;
    key.verify(manifest, &signature).map_err(|_| UpdateError::BadSignature)?;
    serde_json::from_slice(manifest).map_err(|e| UpdateError::BadManifest(e.to_string()))
}

/// Checks a downloaded file against the manifest's hash.
pub fn verify_file(bytes: &[u8], asset: &Asset) -> Result<(), UpdateError> {
    let got = Sha256::digest(bytes).iter().map(|b| format!("{b:02x}")).collect::<String>();
    if !asset.sha256.is_empty() && got == asset.sha256.to_ascii_lowercase() {
        Ok(())
    } else {
        Err(UpdateError::HashMismatch)
    }
}

/// This build's platform key in the manifest's desktop section.
pub fn platform_key() -> &'static str {
    if cfg!(target_os = "windows") {
        "windows-x86_64-msi"
    } else if cfg!(target_os = "macos") {
        "macos-universal-dmg"
    } else if cfg!(target_arch = "aarch64") {
        "linux-aarch64-appimage"
    } else {
        "linux-x86_64-appimage"
    }
}

impl Manifest {
    /// The file for this platform, when the release has one and it is newer
    /// than `current`.
    pub fn update_for(&self, current: &str) -> Option<&Asset> {
        if !newer(&self.version, current) {
            return None;
        }
        self.desktop.as_ref()?.files.get(platform_key())
    }
}

fn newer(candidate: &str, current: &str) -> bool {
    fn parts(v: &str) -> [u64; 3] {
        let mut out = [0; 3];
        let core = v.trim_start_matches('v').split(['-', '+']).next().unwrap_or("");
        for (i, p) in core.split('.').take(3).enumerate() {
            out[i] = p.parse().unwrap_or(0);
        }
        out
    }
    parts(candidate) > parts(current)
}

#[cfg(test)]
mod tests {
    use super::*;
    use p256::ecdsa::signature::Signer;
    use p256::ecdsa::SigningKey;
    use p256::pkcs8::{EncodePublicKey, LineEnding};

    fn signed(manifest: &str) -> (String, String) {
        let sk = SigningKey::from_bytes(&[7u8; 32].into()).unwrap();
        let sig: Signature = sk.sign(manifest.as_bytes());
        let pem = sk.verifying_key().to_public_key_pem(LineEnding::LF).unwrap();
        (STANDARD.encode(sig.to_der().as_bytes()), pem)
    }

    #[test]
    fn verifies_signed_manifests() {
        let manifest = format!(
            r#"{{"version":"9.0.0","images":{{}},"desktop":{{"files":{{"{}":{{"name":"x","url":"https://e/x","sha256":"{}"}}}}}}}}"#,
            platform_key(),
            "2cf24dba5fb0a30e26e83b2ac5b9e29e1b161e5c1fa7425e73043362938b9824"
        );
        let (sig, pem) = signed(&manifest);
        let m = verify_manifest(manifest.as_bytes(), &sig, &pem).unwrap();
        let asset = m.update_for("0.1.0").unwrap();
        assert_eq!(verify_file(b"hello", asset), Ok(()));
        assert_eq!(verify_file(b"hello!", asset), Err(UpdateError::HashMismatch));
        assert!(m.update_for("9.0.0").is_none());
        // One changed byte breaks the signature.
        let tampered = manifest.replace("9.0.0", "9.0.1");
        assert_eq!(verify_manifest(tampered.as_bytes(), &sig, &pem), Err(UpdateError::BadSignature));
    }

    #[test]
    fn rejects_bad_signatures_with_the_release_key() {
        assert!(RELEASE_KEY.contains("BEGIN PUBLIC KEY"));
        let (sig, _) = signed("{}");
        assert_eq!(verify_manifest(b"{}", &sig, RELEASE_KEY), Err(UpdateError::BadSignature));
        assert_eq!(verify_manifest(b"{}", "not base64!", RELEASE_KEY), Err(UpdateError::BadSignature));
    }

    #[test]
    fn compares_versions() {
        assert!(newer("1.10.0", "1.9.9"));
        assert!(!newer("1.0.0", "1.0.0"));
        assert!(!newer("0.9.0", "1.0.0"));
    }
}
