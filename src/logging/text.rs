//! A custom format for text log records, emphasizing readability during runtime.

use std::{
    borrow::Cow,
    error::Error,
    fmt::{self, Write as _},
    mem,
};

use tracing::{
    Event, Level, Subscriber,
    field::{Field, Visit},
};
use tracing_log::NormalizeEvent as _;
use tracing_subscriber::{
    field::RecordFields,
    fmt::{
        FmtContext, FormatEvent, FormatFields, FormattedFields,
        format::Writer,
        time::{ChronoLocal, FormatTime},
    },
    registry::LookupSpan,
};

/// The time at the start of a record: the time of day in the local time zone, with milliseconds.
/// No date, because text records are for people who watch them as they appear.
const TIME_FORMAT: &str = "%H:%M:%S%.3f";

/// The control character that starts the escape sequences of terminals.
const ESCAPE: char = '\x1b';
/// The symbol that a record shows instead of [`ESCAPE`].
const VISIBLE_ESCAPE: &str = "\u{241b}";
/// Stands for the name of a span, before the name of each field that [`TextFields`] formats.
/// It formats the fields of a span when the span is created, without knowing which span that is,
/// so `format_event` replaces this character with the name. It can't be anywhere else in that text:
/// [`Visitor`] escapes it in values, and the escape sequences of the colors don't have it.
const SPAN_NAME: char = '\x1f';

// Escape sequences for the colors of a record.
const BOLD: &str = "\x1b[1m";
const GRAY: &str = "\x1b[90m";
const PURPLE: &str = "\x1b[95m";
const BLUE: &str = "\x1b[94m";
const GREEN: &str = "\x1b[92m";
const YELLOW: &str = "\x1b[93m";
const RED: &str = "\x1b[91m";
const BOLD_RED: &str = "\x1b[1;91m";
const CYAN: &str = "\x1b[36m";
const RESET: &str = "\x1b[0m";

/// Formats a log record as a line of text, which starts with the time that the timer writes.
pub(super) struct TextFormat<T> {
    timer: T,
}

impl TextFormat<ChronoLocal> {
    /// Returns a format whose records start with the local time: see [`TIME_FORMAT`].
    pub(super) fn new() -> Self {
        Self {
            timer: ChronoLocal::new(TIME_FORMAT.to_owned()),
        }
    }
}

impl<S, N, T> FormatEvent<S, N> for TextFormat<T>
where
    S: Subscriber + for<'a> LookupSpan<'a>,
    N: for<'a> FormatFields<'a> + 'static,
    T: FormatTime,
{
    fn format_event(
        &self,
        ctx: &FmtContext<'_, S, N>,
        mut writer: Writer<'_>,
        event: &Event<'_>,
    ) -> fmt::Result {
        // A record of the `log` crate has its level and its source in fields: this reads them.
        let normalized = event.normalized_metadata();
        let metadata = normalized.as_ref().unwrap_or_else(|| event.metadata());
        let colors = writer.has_ansi_escapes();
        let (gray, cyan, reset) = if colors {
            (GRAY, CYAN, RESET)
        } else {
            ("", "", "")
        };

        writer.write_str(gray)?;
        self.timer.format_time(&mut writer)?;
        write!(writer, "{reset} ")?;

        let level = LevelStyle::of(*metadata.level());
        if colors {
            write!(writer, "{}{}{RESET} ", level.color, level.name)?;
        } else {
            write!(writer, "{} ", level.name)?;
        }

        if let Some(file) = metadata.file() {
            writer.write_str(gray)?;
            if let Some(name) = dependency(metadata.target()) {
                write!(writer, "{name}:")?;
            }
            writer.write_str(short_path(file))?;
            if let Some(line) = metadata.line() {
                write!(writer, ":{line}")?;
            }
            write!(writer, "{reset} {cyan}>{reset} ")?;
        }

        let mut visitor = Visitor::for_record(writer.by_ref(), level.message_color);
        event.record(&mut visitor);
        visitor.result?;
        if let Some(scope) = ctx.event_scope() {
            for span in scope.from_root() {
                let extensions = span.extensions();
                if let Some(fields) = extensions.get::<FormattedFields<N>>()
                    && !fields.fields.is_empty()
                {
                    // A span without a name adds nothing: a lone "." would look like a mistake.
                    let name = match span.name() {
                        "" => String::new(),
                        name => format!("{name}."),
                    };
                    write!(writer, " {}", fields.fields.replace(SPAN_NAME, &name))?;
                }
            }
        }
        writeln!(writer)
    }
}

/// Formats the fields of a span, each as `name=value` after a [`SPAN_NAME`] placeholder.
/// They are safe to show in a terminal: see [`Visitor`].
pub(super) struct TextFields;

impl<'writer> FormatFields<'writer> for TextFields {
    fn format_fields<R: RecordFields>(&self, writer: Writer<'writer>, fields: R) -> fmt::Result {
        let mut visitor = Visitor::for_span(writer);
        fields.record(&mut visitor);
        visitor.result
    }
}

/// Writes the message and the fields that it visits, with spaces between them.
///
/// Text in log records can contain untrusted input (e.g., from an HTTP request), which must not
/// control the terminal of whoever reads the logs: an escape sequence could clear the screen, or
/// overwrite other records. So [`ESCAPE`] becomes a visible symbol everywhere, and a message or a
/// value with any other character that a terminal doesn't show as it is gets quoted, which escapes
/// that character. This includes line breaks: one record is always one line.
struct Visitor<'writer> {
    writer: Writer<'writer>,
    /// The color of the message, if it has one. Only a record has a message: a span has none.
    message_color: Option<&'static str>,
    /// Whether the fields are those of a span, whose names start with [`SPAN_NAME`].
    span: bool,
    first: bool,
    result: fmt::Result,
}

impl<'writer> Visitor<'writer> {
    const fn for_record(writer: Writer<'writer>, message_color: Option<&'static str>) -> Self {
        Self {
            writer,
            message_color,
            span: false,
            first: true,
            result: Ok(()),
        }
    }

    const fn for_span(writer: Writer<'writer>) -> Self {
        Self {
            writer,
            message_color: None,
            span: true,
            first: true,
            result: Ok(()),
        }
    }

    /// Writes the message, or a field with its name.
    fn write(&mut self, name: &str, value: &str) -> fmt::Result {
        // Fields that describe a record of the `log` crate: `format_event` shows what they say.
        if name.starts_with("log.") {
            return Ok(());
        }

        let value = visible(value);
        let printable = value.chars().all(is_printable);
        // Only a record has a message. In a span, a field with that name is like any other.
        if name == "message" && !self.span {
            self.write_space()?;
            return self.write_value(self.message_color, &value, !printable);
        }

        let color = self.write_name(name)?;
        // A value without quotes ends at the next space, and has no "=" or quotes of its own.
        let quoted = value.is_empty() || value.contains([' ', '=', '"']) || !printable;
        self.write_value(color, &value, quoted)
    }

    /// Writes the field that lists the causes of an error, from the direct one to the root one,
    /// each with its whole message. The brackets set the list apart, so it has no quotes around it.
    /// A cause has quotes only when it wouldn't end where it seems to without them: when it isn't
    /// printable, when it has a `]`, and when it starts with a quote itself.
    ///
    /// A cause is left out when the message of the error, or of an earlier cause in the list,
    /// contains its message as it is: wrappers often repeat their cause (e.g., the errors of the
    /// Temporal SDK), so nothing is lost. A later message that contains an earlier one changes
    /// nothing, because a short message can be part of a longer one by coincidence.
    fn write_causes(&mut self, name: &str, message: String, direct: &dyn Error) -> fmt::Result {
        let mut shown = vec![message];
        let mut list = String::new();
        let mut cause = Some(direct);
        while let Some(err) = cause {
            let message = err.to_string();
            if !shown.iter().any(|earlier| earlier.contains(&message)) {
                if !list.is_empty() {
                    list.push_str(", ");
                }
                let text = visible(&message);
                let ends_as_it_seems = !text.contains(']') && !text.starts_with('"');
                if ends_as_it_seems && text.chars().all(is_printable) {
                    list.push_str(&text);
                } else {
                    write!(list, "{text:?}")?;
                }
                shown.push(message);
            }
            cause = err.source();
        }
        if list.is_empty() {
            return Ok(());
        }

        let color = self.write_name(&format!("{name}.sources"))?;
        self.write_value(color, &format!("[{list}]"), false)
    }

    /// Writes the space between two fields.
    fn write_space(&mut self) -> fmt::Result {
        if mem::replace(&mut self.first, false) {
            Ok(())
        } else {
            self.writer.write_char(' ')
        }
    }

    /// Writes the name of a field, and returns the color of its value if it has one.
    fn write_name(&mut self, name: &str) -> Result<Option<&'static str>, fmt::Error> {
        self.write_space()?;
        let (cyan, reset) = if self.writer.has_ansi_escapes() {
            (CYAN, RESET)
        } else {
            ("", "")
        };

        self.writer.write_str(cyan)?;
        if self.span {
            self.writer.write_char(SPAN_NAME)?;
        }
        write!(self.writer, "{name}={reset}")?;
        Ok(matches!(name, "error" | "error.sources").then_some(RED))
    }

    fn write_value(
        &mut self,
        color: Option<&'static str>,
        value: &str,
        quoted: bool,
    ) -> fmt::Result {
        let (color, reset) = match color {
            Some(color) if self.writer.has_ansi_escapes() => (color, RESET),
            _ => ("", ""),
        };
        if quoted {
            write!(self.writer, "{color}{value:?}{reset}")
        } else {
            write!(self.writer, "{color}{value}{reset}")
        }
    }
}

impl Visit for Visitor<'_> {
    fn record_str(&mut self, field: &Field, value: &str) {
        if self.result.is_ok() {
            self.result = self.write(field.name(), value);
        }
    }

    fn record_error(&mut self, field: &Field, value: &(dyn Error + 'static)) {
        let message = value.to_string();
        self.record_str(field, &message);
        if let Some(cause) = value.source()
            && self.result.is_ok()
        {
            self.result = self.write_causes(field.name(), message, cause);
        }
    }

    /// Records every other value that isn't a string, and the message: numbers, booleans,
    /// and values that are formatted with `%` or `?`.
    fn record_debug(&mut self, field: &Field, value: &dyn fmt::Debug) {
        self.record_str(field, &format!("{value:?}"));
    }
}

/// Returns the text with a visible symbol instead of every [`ESCAPE`].
fn visible(text: &str) -> Cow<'_, str> {
    if text.contains(ESCAPE) {
        Cow::Owned(text.replace(ESCAPE, VISIBLE_ESCAPE))
    } else {
        Cow::Borrowed(text)
    }
}

/// How the records of a level look.
struct LevelStyle {
    name: &'static str,
    /// The color of the name: the hues of the default format of `tracing`, in their bright
    /// variants.
    color: &'static str,
    /// The color of the message. The levels below the info level have none, so that the records
    /// that matter more stand out.
    message_color: Option<&'static str>,
}

impl LevelStyle {
    const fn of(level: Level) -> Self {
        let (name, color, message_color) = match level {
            Level::TRACE => ("TRC", PURPLE, None),
            Level::DEBUG => ("DBG", BLUE, None),
            Level::INFO => ("INF", GREEN, Some(BOLD)),
            Level::WARN => ("WRN", YELLOW, Some(BOLD)),
            Level::ERROR => ("ERR", BOLD_RED, Some(BOLD)),
        };
        Self {
            name,
            color,
            message_color,
        }
    }
}

/// The crates of Expeditor itself: the library and the binary.
const OWN_CRATES: [&str; 2] = ["expeditor", "expo"];

/// Returns the name of the crate that a record comes from, if that crate is a dependency. The
/// target of a record is the path of the module that logged it, unless that code chose another.
fn dependency(target: &str) -> Option<&str> {
    let name = target.split_once("::").map_or(target, |(name, _)| name);
    (!OWN_CRATES.contains(&name)).then_some(name)
}

/// Returns the last directory and the name of a source file, which is enough to find it.
/// The full path of a file in a dependency is long, and says where that dependency was built.
fn short_path(file: &str) -> &str {
    let mut parts = file.rsplitn(3, '/');
    match (parts.next(), parts.next(), parts.next()) {
        (Some(_name), Some(_directory), Some(rest)) => file.get(rest.len() + 1..).unwrap_or(file),
        _ => file,
    }
}

/// Reports whether a terminal shows the character as it is. Control characters, line breaks,
/// and invisible formatting characters (e.g., a bidirectional override) are not printable.
fn is_printable(character: char) -> bool {
    // The standard library knows: it escapes what isn't printable, and these 3 characters.
    matches!(character, '"' | '\'' | '\\') || character.escape_debug().len() == 1
}

#[cfg(test)]
mod tests {
    use std::{
        io,
        net::Ipv4Addr,
        sync::{Arc, Mutex},
    };

    use tracing::{debug, error, info, info_span, trace, warn};
    use tracing_log::{LogTracer, log};
    use tracing_subscriber::{fmt::layer, layer::SubscriberExt as _, registry};

    use super::*;

    /// An escape sequence that clears the screen of a terminal.
    const CLEAR_SCREEN: &str = "\x1b[2J";

    /// A clock that always shows the same time.
    struct FixedTime;

    impl FormatTime for FixedTime {
        fn format_time(&self, w: &mut Writer<'_>) -> fmt::Result {
            w.write_str("12:34:56.789")
        }
    }

    /// An error with a message, and maybe with a cause.
    #[derive(Debug)]
    struct Failure(&'static str, Option<Box<Self>>);

    impl fmt::Display for Failure {
        fn fmt(&self, f: &mut fmt::Formatter<'_>) -> fmt::Result {
            f.write_str(self.0)
        }
    }

    impl Error for Failure {
        fn source(&self) -> Option<&(dyn Error + 'static)> {
            let cause: &(dyn Error + 'static) = self.1.as_deref()?;
            Some(cause)
        }
    }

    /// Returns an error with the first message, whose chain of causes has the other messages.
    fn failure(messages: &[&'static str]) -> Failure {
        let (first, causes) = messages.split_first().unwrap();
        let cause = (!causes.is_empty()).then(|| Box::new(failure(causes)));
        Failure(first, cause)
    }

    /// Text that is the same with `%` and with `?`, without the quotes and escapes of a string.
    struct Raw(&'static str);

    impl fmt::Display for Raw {
        fn fmt(&self, f: &mut fmt::Formatter<'_>) -> fmt::Result {
            f.write_str(self.0)
        }
    }

    impl fmt::Debug for Raw {
        fn fmt(&self, f: &mut fmt::Formatter<'_>) -> fmt::Result {
            f.write_str(self.0)
        }
    }

    /// Collects what the logger writes.
    #[derive(Clone, Default)]
    struct Output(Arc<Mutex<Vec<u8>>>);

    impl io::Write for Output {
        fn write(&mut self, buf: &[u8]) -> io::Result<usize> {
            let Ok(mut output) = self.0.lock() else {
                return Err(io::Error::other("another writer panicked"));
            };
            output.extend_from_slice(buf);
            Ok(buf.len())
        }

        fn flush(&mut self) -> io::Result<()> {
            Ok(())
        }
    }

    /// Returns the records that the given function logs, with or without colors.
    fn logged(colors: bool, log: impl FnOnce()) -> String {
        let output = Output::default();
        let writer = output.clone();
        let layer = layer()
            .event_format(TextFormat { timer: FixedTime })
            .fmt_fields(TextFields)
            .with_ansi(colors)
            .with_writer(move || writer.clone());

        tracing::subscriber::with_default(registry().with(layer), log);

        let bytes = output.0.lock().unwrap().clone();
        String::from_utf8(bytes).unwrap()
    }

    /// Replaces the line number in the source of every record with `N`, so that a test can expect
    /// a whole record. `source_has_the_line_of_the_log_call` checks the number itself.
    fn without_line_numbers(logs: &str) -> String {
        let mut result = String::new();
        let mut rest = logs;
        while let Some((before, after)) = rest.split_once("text.rs:") {
            result.push_str(before);
            result.push_str("text.rs:N");
            rest = after.trim_start_matches(|c: char| c.is_ascii_digit());
        }
        result + rest
    }

    /// Returns what follows the message `m` in the only record that the given function logs.
    fn fields_after_message(log: impl FnOnce()) -> String {
        let logs = logged(false, log);
        let (_, fields) = logs.split_once(" m ").unwrap();
        fields.strip_suffix('\n').unwrap().to_owned()
    }

    #[test]
    fn record_is_time_level_source_message_and_fields() {
        let logs = logged(false, || {
            info!(
                address = "localhost:7233",
                attempts = 3,
                versioned = true,
                "connecting to Temporal"
            );
        });

        assert_eq!(
            without_line_numbers(&logs),
            "12:34:56.789 INF logging/text.rs:N > connecting to Temporal address=localhost:7233 \
             attempts=3 versioned=true\n"
        );
    }

    #[test]
    fn levels_have_names_of_three_letters() {
        let logs = logged(false, || {
            trace!("m");
            debug!("m");
            info!("m");
            warn!("m");
            error!("m");
        });

        let levels: Vec<_> = logs
            .lines()
            .map(|record| record.split(' ').nth(1).unwrap())
            .collect();
        assert_eq!(levels, ["TRC", "DBG", "INF", "WRN", "ERR"]);
    }

    #[test]
    fn source_has_the_line_of_the_log_call() {
        let before = line!();
        let logs = logged(false, || info!("m"));
        let after = line!();

        let (_, rest) = logs.split_once("text.rs:").unwrap();
        let (line, _) = rest.split_once(' ').unwrap();
        let line: u32 = line.parse().unwrap();
        assert!((before..=after).contains(&line), "{logs}");
    }

    #[test]
    fn source_is_the_last_directory_and_the_file() {
        let cases = [
            ("src/main.rs", "src/main.rs"),
            ("src/temporal/activities.rs", "temporal/activities.rs"),
            (
                "/root/.cargo/registry/src/index.crates.io-1949/temporalio-sdk-core-0.13.0/src/\
                 worker/mod.rs",
                "worker/mod.rs",
            ),
            ("main.rs", "main.rs"),
        ];

        for (file, want) in cases {
            assert_eq!(short_path(file), want, "{file}");
        }
    }

    #[test]
    fn source_of_a_dependency_starts_with_its_crate() {
        let logs = logged(false, || {
            info!(target: "h2::codec::framed_read", "m");
            info!(target: "hyper_util", "m");
            info!(target: "expo::cli", "m");
            info!(target: "expeditor", "m");
        });

        let logs = without_line_numbers(&logs);
        let sources: Vec<_> = logs
            .lines()
            .map(|record| record.split(' ').nth(2).unwrap())
            .collect();
        assert_eq!(
            sources,
            [
                "h2:logging/text.rs:N",
                "hyper_util:logging/text.rs:N",
                "logging/text.rs:N",
                "logging/text.rs:N"
            ]
        );
    }

    #[test]
    fn record_of_the_log_crate_has_its_own_source() {
        // Fails when another test of this process has installed it: then it is in place.
        drop(LogTracer::init());

        let logs = logged(false, || log::info!("from the log crate"));

        assert_eq!(
            without_line_numbers(&logs),
            "12:34:56.789 INF logging/text.rs:N > from the log crate\n"
        );
    }

    #[test]
    fn record_without_a_source_file_or_line_leaves_that_part_out() {
        // Fails when another test of this process has installed it: then it is in place.
        drop(LogTracer::init());
        let log = |file, line| {
            let record = log::Record::builder()
                .level(log::Level::Info)
                .target("expeditor")
                .file(file)
                .line(line)
                .args(format_args!("m"))
                .build();
            log::logger().log(&record);
        };

        let logs = logged(false, || {
            log(None, None);
            log(Some("src/config.rs"), None);
        });

        assert_eq!(
            logs,
            "12:34:56.789 INF m\n12:34:56.789 INF src/config.rs > m\n"
        );
    }

    #[test]
    fn message_that_a_terminal_would_act_on_is_quoted() {
        let cases = [
            ("first\nsecond", r#""first\nsecond""#),
            ("over\rwritten", r#""over\rwritten""#),
            ("right\u{202e}to left", r#""right\u{202e}to left""#),
            (r#"say "hi" to C:\"#, r#"say "hi" to C:\"#),
        ];

        for (message, want) in cases {
            let logs = logged(false, || info!("{message}"));

            let (_, logged_message) = logs.split_once(" > ").unwrap();
            assert_eq!(logged_message, format!("{want}\n"));
        }
    }

    #[test]
    fn string_values_are_quoted_only_when_they_need_it() {
        let cases = [
            ("localhost:7233", "k=localhost:7233"),
            (r"C:\path\to", r"k=C:\path\to"),
            ("two words", r#"k="two words""#),
            ("", r#"k="""#),
            ("a=b", r#"k="a=b""#),
            (r#"say "hi""#, r#"k="say \"hi\"""#),
            ("line\nbreak", r#"k="line\nbreak""#),
        ];

        for (value, want) in cases {
            assert_eq!(fields_after_message(|| info!(k = value, "m")), want);
        }
    }

    #[test]
    fn other_values_follow_the_rules_of_strings() {
        let err: &dyn Error = &io::Error::other("disk full");

        let fields = fields_after_message(|| {
            info!(
                display = %Ipv4Addr::LOCALHOST,
                debug = ?Some(1),
                float = 1.5,
                error = err,
                "m"
            );
        });

        assert_eq!(
            fields,
            r#"display=127.0.0.1 debug=Some(1) float=1.5 error="disk full""#
        );
    }

    #[test]
    fn escape_sequences_never_reach_the_terminal() {
        let log = || {
            let err: &dyn Error = &io::Error::other(CLEAR_SCREEN);
            info!(
                text = CLEAR_SCREEN,
                display = %Raw(CLEAR_SCREEN),
                debug = ?Raw(CLEAR_SCREEN),
                error = err,
                "clear {CLEAR_SCREEN}"
            );
        };

        let plain = logged(false, log);
        let colored = logged(true, log);

        assert_eq!(
            without_line_numbers(&plain),
            "12:34:56.789 INF logging/text.rs:N > clear \u{241b}[2J text=\u{241b}[2J \
             display=\u{241b}[2J debug=\u{241b}[2J error=\u{241b}[2J\n"
        );
        assert!(!plain.contains(ESCAPE), "{plain:?}");
        assert!(!colored.contains(CLEAR_SCREEN), "{colored:?}");
    }

    #[test]
    fn error_value_is_followed_by_its_causes() {
        let log = || {
            let err: &dyn Error = &failure(&[
                "transport error",
                "tcp connect error",
                "Connection refused (os error 61)",
            ]);
            warn!(error = err, attempt = 2, "m");
        };

        assert_eq!(
            fields_after_message(log),
            "error=\"transport error\" error.sources=[tcp connect error, Connection refused (os \
             error 61)] attempt=2"
        );
        let colored = logged(true, log);
        let (_, fields) = colored.split_once("m\x1b[0m ").unwrap();
        assert_eq!(
            fields,
            "\x1b[36merror=\x1b[0m\x1b[91m\"transport error\"\x1b[0m \
             \x1b[36merror.sources=\x1b[0m\x1b[91m[tcp connect error, Connection refused (os \
             error 61)]\x1b[0m \x1b[36mattempt=\x1b[0m2\n"
        );
    }

    #[test]
    fn cause_is_skipped_when_an_earlier_message_contains_it() {
        let cases: [(&[&str], &str); 4] = [
            // The chain of a connection that the server refuses, as the Temporal SDK reports it.
            (
                &[
                    "failed to connect",
                    r#"Server error: Error(ConnectError("tcp connect error", 127.0.0.1:7233))"#,
                    "transport error",
                    "tcp connect error",
                    "tcp connect error",
                    "Connection refused (os error 61)",
                ],
                "error=\"failed to connect\" error.sources=[Server error: \
                 Error(ConnectError(\"tcp connect error\", 127.0.0.1:7233)), transport error, \
                 Connection refused (os error 61)]",
            ),
            // The message of the error itself counts as an earlier one.
            (
                &["validation failed: not found", "not found", "disk full"],
                "error=\"validation failed: not found\" error.sources=[disk full]",
            ),
            // Without any cause left, there is no list.
            (
                &["validation failed: not found", "not found"],
                "error=\"validation failed: not found\"",
            ),
            // A cause is kept when only a later one contains it: short messages are parts of
            // longer ones by coincidence too, and each is a level of the chain.
            (
                &["failed", "timed out", "request timed out after 10s"],
                "error=failed error.sources=[timed out, request timed out after 10s]",
            ),
        ];

        for (messages, want) in cases {
            let fields = fields_after_message(|| {
                let err: &dyn Error = &failure(messages);
                info!(error = err, "m");
            });

            assert_eq!(fields, want, "{messages:?}");
        }
    }

    #[test]
    fn cause_that_would_not_end_where_it_seems_to_is_quoted() {
        let cases = [
            // It could end the list, and add what looks like fields of the record.
            (
                "a] admin=true",
                r#"error=top error.sources=["a] admin=true"]"#,
            ),
            // Without quotes of its own, it would look like a quoted cause.
            (r#""a", b"#, r#"error=top error.sources=["\"a\", b"]"#),
        ];

        for (cause, want) in cases {
            let fields = fields_after_message(|| {
                let err: &dyn Error = &failure(&["top", cause]);
                info!(error = err, "m");
            });

            assert_eq!(fields, want);
        }
    }

    #[test]
    fn causes_of_an_error_are_safe_to_show() {
        let fields = fields_after_message(|| {
            let err: &dyn Error = &failure(&["top", CLEAR_SCREEN, "two\nlines"]);
            info!(error = err, "m");
        });

        assert_eq!(
            fields,
            "error=top error.sources=[\u{241b}[2J, \"two\\nlines\"]"
        );
    }

    #[test]
    fn span_fields_follow_the_fields_of_the_record() {
        let fields = fields_after_message(|| {
            let outer = info_span!("outer", request = 7);
            let _outer = outer.enter();
            let inner = info_span!("inner", user = "ann");
            let _inner = inner.enter();
            info!(k = 1, "m");
        });

        assert_eq!(fields, "k=1 outer.request=7 inner.user=ann");
    }

    #[test]
    fn span_field_that_is_recorded_later_has_the_name_of_its_span_too() {
        let fields = fields_after_message(|| {
            let span = info_span!("s", early = 1, late = tracing::field::Empty);
            let _span = span.enter();
            span.record("late", 2);
            info!(k = 0, "m");
        });

        assert_eq!(fields, "k=0 s.early=1 s.late=2");
    }

    #[test]
    fn span_without_a_name_adds_nothing_to_the_names_of_its_fields() {
        let fields = fields_after_message(|| {
            let _span = info_span!("", id = 5).entered();
            info!(k = 1, "m");
        });

        assert_eq!(fields, "k=1 id=5");
    }

    #[test]
    fn span_without_fields_adds_nothing_to_a_record() {
        let logs = logged(false, || {
            let _span = info_span!("idle").entered();
            info!(k = 1, "m");
        });

        assert!(logs.ends_with(" > m k=1\n"), "{logs:?}");
    }

    #[test]
    fn span_field_named_message_is_a_field_like_any_other() {
        let fields = fields_after_message(|| {
            let _span = info_span!("s", message = "x").entered();
            info!(k = 1, "m");
        });

        assert_eq!(fields, "k=1 s.message=x");
    }

    #[test]
    fn colors_set_the_parts_of_a_record_apart() {
        let logs = logged(true, || warn!(key = "value", "message"));

        assert_eq!(
            without_line_numbers(&logs),
            "\x1b[90m12:34:56.789\x1b[0m \x1b[93mWRN\x1b[0m \x1b[90mlogging/text.rs:N\x1b[0m \
             \x1b[36m>\x1b[0m \x1b[1mmessage\x1b[0m \x1b[36mkey=\x1b[0mvalue\n"
        );
    }

    #[test]
    fn colors_tell_the_levels_apart() {
        let logs = logged(true, || {
            trace!("m");
            debug!("m");
            info!("m");
            warn!("m");
            error!("m");
        });

        let levels: Vec<_> = logs
            .lines()
            .map(|record| record.split(' ').nth(1).unwrap())
            .collect();
        assert_eq!(
            levels,
            [
                "\x1b[95mTRC\x1b[0m",
                "\x1b[94mDBG\x1b[0m",
                "\x1b[92mINF\x1b[0m",
                "\x1b[93mWRN\x1b[0m",
                "\x1b[1;91mERR\x1b[0m"
            ]
        );
    }

    #[test]
    fn colors_make_messages_stand_out_except_below_the_info_level() {
        let logs = logged(true, || {
            trace!("m");
            debug!("m");
            info!("m");
            warn!("m");
            error!("m");
        });

        let messages: Vec<_> = logs
            .lines()
            .map(|record| record.rsplit(' ').next().unwrap())
            .collect();
        assert_eq!(
            messages,
            [
                "m",
                "m",
                "\x1b[1mm\x1b[0m",
                "\x1b[1mm\x1b[0m",
                "\x1b[1mm\x1b[0m"
            ]
        );
    }

    #[test]
    fn colors_make_the_value_of_an_error_field_stand_out() {
        let logs = logged(true, || {
            let _span = info_span!("s", error = "in a span").entered();
            warn!(error = "disk full", error_count = 2, "m");
        });

        let (_, fields) = logs.split_once("m\x1b[0m ").unwrap();
        assert_eq!(
            fields,
            "\x1b[36merror=\x1b[0m\x1b[91m\"disk full\"\x1b[0m \x1b[36merror_count=\x1b[0m2 \
             \x1b[36ms.error=\x1b[0m\x1b[91m\"in a span\"\x1b[0m\n"
        );
    }
}
