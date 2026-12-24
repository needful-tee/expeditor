//! Build script: tells the compiler which version the binary reports, in the `EXPO_VERSION`
//! environment variable, which the code reads with `env!`.

use std::{path::Path, process::Command};

fn main() {
    println!("cargo::rustc-env=EXPO_VERSION={}", version());

    // Cargo reruns this script only when one of these paths changes. The version of a local build
    // also depends on the commits and the tags of its repository, which aren't files of the
    // package. The "dirty" mark can still be stale, until the next build after a change in one of
    // these paths: it describes all the tracked files of the repository, not only the Rust ones.
    for path in ["build.rs", "Cargo.toml", "Cargo.lock", "src"] {
        println!("cargo::rerun-if-changed={path}");
    }
    for name in ["HEAD", "refs", "packed-refs"] {
        // A path that doesn't exist would make Cargo rerun this script in every build.
        if let Some(path) = git(&["rev-parse", "--git-path", name])
            && Path::new(&path).exists()
        {
            println!("cargo::rerun-if-changed={path}");
        }
    }
}

/// Returns the version of the package for a release build: a clean checkout of the tag of that
/// version (with or without a `v` prefix). Any other build is a local one, and gets the output
/// of `git describe`. Without a Git repository or the `git` command, e.g. when building from a
/// source archive, all that is left is the version of the package.
fn version() -> String {
    let package = env!("CARGO_PKG_VERSION");
    match git(&["describe", "--tags", "--always", "--dirty"]) {
        Some(described) if described.strip_prefix('v') != Some(package) => described,
        _ => package.to_owned(),
    }
}

/// Runs a Git command in the package's directory, and returns what it printed if it succeeded.
fn git(args: &[&str]) -> Option<String> {
    let output = Command::new("git").args(args).output().ok()?;
    if !output.status.success() {
        return None;
    }
    let text = String::from_utf8(output.stdout).ok()?;
    let text = text.trim();
    (!text.is_empty()).then(|| text.to_owned())
}
