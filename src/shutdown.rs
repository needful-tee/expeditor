//! The deadline of a shutdown.

use std::time::Duration;

use tokio::time::sleep;
use tokio_util::sync::CancellationToken;

/// A component was still running when the time to shut down ran out.
#[derive(Debug, Clone, Copy, PartialEq, Eq, thiserror::Error)]
#[error("the shutdown didn't complete within {0:?}")]
pub struct DeadlineExceeded(pub Duration);

/// Runs a component until it ends, but gives up on one that is still running when a grace period
/// has passed since the shutdown request.
///
/// Giving up on the component means dropping its future. That cancels whatever it is waiting for,
/// and still releases what it owns, unlike a process exit in the middle of its work.
///
/// # Errors
///
/// Fails when the grace period ends before the component does.
pub async fn within_deadline<F: Future>(
    component: F,
    shutdown: &CancellationToken,
    grace_period: Duration,
) -> Result<F::Output, DeadlineExceeded> {
    let deadline = async {
        shutdown.cancelled().await;
        sleep(grace_period).await;
    };

    tokio::select! {
        biased; // A component that ends exactly at the deadline has made it.
        output = component => Ok(output),
        () = deadline => Err(DeadlineExceeded(grace_period)),
    }
}

#[cfg(test)]
mod tests {
    use std::future;

    use tokio::time::Instant;

    use super::*;

    const GRACE_PERIOD: Duration = Duration::from_secs(10);
    const LONG_TIME: Duration = Duration::from_secs(3600);
    const TIES: u32 = 32;

    // These tests run on a paused clock, which jumps to the next timer whenever all the tasks
    // are waiting: they take no real time, and the durations that they measure are exact.

    #[tokio::test(start_paused = true)]
    async fn component_that_ends_in_time_returns_its_output() {
        // The component ends at the very moment of the deadline. If the two were equals,
        // the deadline would win about half of these ties: enough attempts make that certain.
        for attempt in 1..=TIES {
            let shutdown = CancellationToken::new();
            shutdown.cancel();
            let component = async {
                sleep(GRACE_PERIOD).await;
                "done"
            };

            let result = within_deadline(component, &shutdown, GRACE_PERIOD).await;

            assert_eq!(result, Ok("done"), "attempt {attempt}");
        }
    }

    #[tokio::test(start_paused = true)]
    async fn component_that_never_ends_is_abandoned_at_the_deadline() {
        let shutdown = CancellationToken::new();
        shutdown.cancel();
        let start = Instant::now();

        let result = within_deadline(future::pending::<()>(), &shutdown, GRACE_PERIOD).await;

        assert_eq!(result, Err(DeadlineExceeded(GRACE_PERIOD)));
        assert_eq!(start.elapsed(), GRACE_PERIOD);
    }

    #[tokio::test(start_paused = true)]
    async fn grace_period_starts_at_the_shutdown_request() {
        let shutdown = CancellationToken::new();
        let requester = tokio::spawn({
            let shutdown = shutdown.clone();
            async move {
                sleep(LONG_TIME).await;
                shutdown.cancel();
            }
        });
        let start = Instant::now();

        let result = within_deadline(future::pending::<()>(), &shutdown, GRACE_PERIOD).await;

        assert_eq!(result, Err(DeadlineExceeded(GRACE_PERIOD)));
        assert_eq!(start.elapsed(), LONG_TIME + GRACE_PERIOD);
        requester.await.unwrap();
    }

    #[tokio::test(start_paused = true)]
    async fn no_deadline_without_a_shutdown_request() {
        let shutdown = CancellationToken::new();
        let component = sleep(LONG_TIME);

        let result = within_deadline(component, &shutdown, GRACE_PERIOD).await;

        assert_eq!(result, Ok(()));
    }
}
