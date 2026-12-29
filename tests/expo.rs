//! Black-box tests of the `expo` binary: they run it as a child process, and check how it exits and
//! what it prints. None of them needs a Temporal server.

#![expect(
    clippy::tests_outside_test_module,
    reason = "An integration test is a crate of its own, which is test code as a whole."
)]

use std::{
    fs,
    net::{TcpListener, TcpStream},
    path::{Path, PathBuf},
    process::{self, Command, Output, Stdio},
    sync::{
        Arc,
        atomic::{AtomicBool, Ordering},
    },
    thread,
    time::{SystemTime, UNIX_EPOCH},
};

/// Address of a Temporal server that doesn't exist: nothing listens on this port,
/// so a connection attempt fails at once.
const NO_SERVER: &str = "127.0.0.1:1";

/// How a run of `expo` ended, and what it printed.
struct Run {
    /// The exit status, or nothing if a signal killed the process.
    status: Option<i32>,
    stdout: String,
    stderr: String,
}

impl Run {
    fn new(output: Output) -> Self {
        Self {
            status: output.status.code(),
            stdout: String::from_utf8(output.stdout).unwrap(),
            stderr: String::from_utf8(output.stderr).unwrap(),
        }
    }
}

/// Returns a command that runs `expo` with the given arguments, without colors in its logs,
/// in a directory that has no default configuration file.
fn expo(args: &[&str]) -> Command {
    let mut command = Command::new(env!("CARGO_BIN_EXE_expo"));
    command
        .args(args)
        .current_dir(env!("CARGO_TARGET_TMPDIR"))
        .env("NO_COLOR", "1");
    command
}

/// Runs the command, and waits for it to exit.
fn run(command: &mut Command) -> Run {
    Run::new(command.output().unwrap())
}

/// A configuration file of one test, which is removed at the end of that test.
struct ConfigFile(PathBuf);

impl ConfigFile {
    /// Writes the file. Every test has to choose another name. The name of the file also has the ID
    /// of this process, so test runs that share a target directory don't overwrite each other's
    /// files.
    fn new(name: &str, text: &str) -> Self {
        let name = format!("{}-{name}", process::id());
        let path = Path::new(env!("CARGO_TARGET_TMPDIR")).join(name);
        fs::write(&path, text).unwrap();
        Self(path)
    }

    /// Writes a file that names the Temporal server at the given address.
    fn for_server(name: &str, address: &str) -> Self {
        Self::new(name, &format!("[temporal]\naddress = \"{address}\"\n"))
    }

    fn path(&self) -> &str {
        self.0.to_str().unwrap()
    }
}

impl Drop for ConfigFile {
    fn drop(&mut self) {
        // A file that can't be removed stays in Cargo's directory for the files of tests.
        drop(fs::remove_file(&self.0));
    }
}

#[test]
fn version_flags_print_the_version() {
    for flag in ["--version", "-V"] {
        let run = run(&mut expo(&[flag]));

        assert_eq!(run.status, Some(0), "{flag}");
        assert_eq!(
            run.stdout,
            concat!("expo ", env!("EXPO_VERSION"), "\n"),
            "{flag}"
        );
        assert_eq!(run.stderr, "", "{flag}");
    }
}

#[test]
fn help_flags_print_the_usage() {
    for flag in ["--help", "-h"] {
        let run = run(&mut expo(&[flag]));

        assert_eq!(run.status, Some(0), "{flag}");
        for text in [
            "Usage: expo",
            "--quiet",
            "--verbose",
            "--json",
            "--config",
            "--version",
        ] {
            assert!(run.stdout.contains(text), "{flag}: {text}");
        }
        assert_eq!(run.stderr, "", "{flag}");
    }
}

#[test]
fn invalid_arguments_exit_with_status_2() {
    for argument in ["--unknown", "stray"] {
        let run = run(&mut expo(&[argument]));

        assert_eq!(run.status, Some(2), "{argument}");
        assert_eq!(run.stdout, "", "{argument}");
        assert_ne!(run.stderr, "", "{argument}");
    }
}

#[test]
fn missing_config_file_is_an_error_on_stderr() {
    let run = run(&mut expo(&["--config", "no-such-file.toml"]));

    assert_eq!(run.status, Some(1));
    assert_eq!(run.stdout, "");
    assert!(run.stderr.starts_with("Error: "), "{}", run.stderr);
}

#[test]
fn invalid_config_file_is_an_error_with_its_path_and_line() {
    let file = ConfigFile::new("invalid.toml", "[temporal]\nunknown = 1\n");
    let path = file.path();

    let run = run(&mut expo(&["--config", path]));

    assert_eq!(run.status, Some(1));
    assert_eq!(run.stdout, "");
    assert!(run.stderr.starts_with("Error: "), "{}", run.stderr);
    assert!(run.stderr.contains(path), "{}", run.stderr);
    assert!(run.stderr.contains("unknown = 1"), "{}", run.stderr);
}

#[test]
fn unreachable_server_is_a_fatal_error_in_the_logs() {
    let file = ConfigFile::for_server("unreachable.toml", NO_SERVER);

    let run = run(&mut expo(&["--config", file.path()]));

    assert_eq!(run.status, Some(1));
    let fatal = run.stdout.lines().last().unwrap();
    assert!(fatal.contains(" ERR src/main.rs:"), "{fatal}");
    // The message of the error is short, and its causes follow in a list.
    let (_, causes) = fatal
        .split_once(r#" fatal error error="failed to connect to Temporal" error.sources=["#)
        .unwrap_or_else(|| panic!("{fatal}"));
    assert!(causes.ends_with(']'), "{fatal}");
    assert_eq!(run.stderr, "");
}

#[test]
fn quiet_flag_hides_info_records() {
    let file = ConfigFile::for_server("quiet.toml", NO_SERVER);

    let default = run(&mut expo(&["--config", file.path()]));
    let quiet = run(&mut expo(&["--quiet", "--config", file.path()]));

    assert!(default.stdout.contains(" INF "), "{}", default.stdout);
    assert_eq!(quiet.status, Some(1));
    // Only the fatal error is left.
    let [fatal] = quiet.stdout.lines().collect::<Vec<_>>()[..] else {
        panic!("{}", quiet.stdout);
    };
    assert!(fatal.contains(" ERR src/main.rs:"), "{fatal}");
    assert_eq!(quiet.stderr, "");
}

#[test]
fn verbose_flags_keep_info_records() {
    let file = ConfigFile::for_server("verbose.toml", NO_SERVER);

    for flag in ["--verbose", "-vv"] {
        let run = run(&mut expo(&[flag, "--config", file.path()]));

        assert_eq!(run.status, Some(1), "{flag}");
        assert!(run.stdout.contains(" INF "), "{flag}: {}", run.stdout);
        assert_eq!(run.stderr, "", "{flag}");
    }
}

#[test]
fn text_logs_start_with_the_local_time_of_day() {
    /// A time zone that no machine is in by accident: 5 hours and 45 minutes ahead of UTC.
    const TIME_ZONE: &str = "EXPO-05:45";
    const OFFSET: u64 = 5 * 3600 + 45 * 60;
    const DAY: u64 = 24 * 3600;
    let file = ConfigFile::for_server("local-time.toml", NO_SERVER);
    let local_time_of_day = || {
        let now = SystemTime::now().duration_since(UNIX_EPOCH).unwrap();
        (now.as_secs() + OFFSET) % DAY
    };

    let before = local_time_of_day();
    let run = run(expo(&["--config", file.path()]).env("TZ", TIME_ZONE));
    let after = local_time_of_day();

    // The first record is "HH:MM:SS.mmm INF ...".
    let (time, rest) = run.stdout.split_once(' ').unwrap();
    assert!(rest.starts_with("INF "), "{}", run.stdout);
    let (seconds, milliseconds) = time.split_once('.').unwrap();
    assert_eq!(milliseconds.len(), 3, "{time}");
    let parts: Vec<u64> = seconds
        .split(':')
        .map(|part| part.parse().unwrap())
        .collect();
    let [hours, minutes, seconds] = parts[..] else {
        panic!("{time}");
    };
    // How long after `before` the record was logged, also when midnight is in between.
    let logged = hours * 3600 + minutes * 60 + seconds;
    let elapsed = (logged + DAY - before) % DAY;
    assert!(elapsed <= (after + DAY - before) % DAY, "{time}");
}

#[test]
fn json_logs_go_to_stderr() {
    let file = ConfigFile::for_server("json.toml", NO_SERVER);

    let run = run(&mut expo(&["--json", "--config", file.path()]));

    assert_eq!(run.status, Some(1));
    assert_eq!(run.stdout, "");
    for line in run.stderr.lines() {
        assert!(line.starts_with('{') && line.ends_with('}'), "{line}");
    }
    let fatal = run.stderr.lines().last().unwrap();
    assert!(fatal.contains(r#""level":"ERROR""#), "{fatal}");
    assert!(
        fatal.contains(r#""error":"failed to connect to Temporal","error.sources":["#),
        "{fatal}"
    );
}

#[test]
fn text_logs_have_colors_unless_no_color_is_set() {
    const ESCAPE: char = '\x1b';
    let file = ConfigFile::for_server("colors.toml", NO_SERVER);
    let args = ["--config", file.path()];

    // The output of these runs is a pipe, not a terminal, and that makes no difference.
    let colored = run(expo(&args).env_remove("NO_COLOR"));
    let plain = run(expo(&args).env("NO_COLOR", "1"));

    assert!(colored.stdout.contains(ESCAPE), "{}", colored.stdout);
    assert!(!plain.stdout.contains(ESCAPE), "{}", plain.stdout);
}

#[test]
fn signal_during_startup_is_a_graceful_shutdown() {
    for signal in ["INT", "TERM"] {
        // A server that accepts a connection and then says nothing keeps `expo` connecting.
        let server = TcpListener::bind("127.0.0.1:0").unwrap();
        let address = server.local_addr().unwrap();
        let name = format!("signal-{signal}.toml");
        let file = ConfigFile::for_server(&name, &address.to_string());
        let child = expo(&["--config", file.path()])
            .stdout(Stdio::piped())
            .stderr(Stdio::piped())
            .spawn()
            .unwrap();

        // This thread sends the signal once `expo` has connected, which is after it has started
        // to listen for signals. It returns the connection, to keep it open until `expo` exits.
        let exited = Arc::new(AtomicBool::new(false));
        let interrupter = thread::spawn({
            let exited = Arc::clone(&exited);
            let pid = child.id().to_string();
            move || {
                let connection = server.accept();
                // The process ID of a child that has exited may belong to another process by now.
                if !exited.load(Ordering::SeqCst) {
                    let kill = Command::new("kill")
                        .args([&format!("-{signal}"), &pid])
                        .status();
                    assert!(kill.unwrap().success());
                }
                connection
            }
        });

        let output = child.wait_with_output();
        // If `expo` exited without connecting, which the assertions below report, the thread
        // is still waiting for a connection: this one lets it end. All of this comes before
        // anything that can fail, so that a failure doesn't leave the thread behind.
        exited.store(true, Ordering::SeqCst);
        drop(TcpStream::connect(address));
        let interrupter = interrupter.join();

        let run = Run::new(output.unwrap());
        drop(interrupter.unwrap());
        assert_eq!(run.status, Some(0), "{signal}: {}", run.stdout);
        assert!(run.stdout.contains(&format!("SIG{signal}")), "{signal}");
        assert_eq!(run.stderr, "", "{signal}");
    }
}
