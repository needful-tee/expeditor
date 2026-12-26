//! Temporal activities: the side effects that workflows ask for.

#![expect(
    missing_debug_implementations,
    reason = "The `#[activities]` macro generates a type without `Debug` for each activity."
)]

use temporalio_macros::activities;
use temporalio_sdk::activities::{ActivityContext, ActivityError};

/// Stands in for Expeditor's workflows and activities until they exist:
/// the Temporal SDK refuses to create a worker with nothing registered.
#[derive(Debug, Clone, Copy)]
pub struct Placeholder;

#[activities]
impl Placeholder {
    /// Does nothing.
    ///
    /// # Errors
    ///
    /// Never fails.
    #[activity]
    #[expect(clippy::unnecessary_wraps, reason = "An activity returns a `Result`.")]
    pub fn noop(_ctx: ActivityContext) -> Result<(), ActivityError> {
        Ok(())
    }
}
