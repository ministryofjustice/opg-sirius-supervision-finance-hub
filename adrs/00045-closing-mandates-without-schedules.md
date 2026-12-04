# 45. Closing mandates without schedules

Date: 2026-12-05

## Status

Accepted

## Context

There has been a long-running issue with Allpay where mandate closure has been failing with a 500 Internal Server Error.
After investigations, it appears the route cause of this is logic within Allpay that prevents a mandate being closed with
a future closure date if there is no payment scheduled. While this is a legitimate validation error, it is only occurring
because the check is being performed on an already closed mandate, which is then throwing an unexpected server error instead
of the correct validation. This is a known issue with Allpay, and they have confirmed that they will be fixing this in a 
future release. In the meantime, they have added additional validation for closing mandates with a future closure date
where no schedule exists, and clarified the behaviour.

## Decision

Our closure date logic will be updated to use today's date if no future collections exist, as opposed to defaulting to 
tomorrow's date. In addition, we will catch the specific validation error in the event that a scheduled payment exists on
our system but had already been cancelled in Allpay, and retry the closure with today's date. This is a common occurrence
where the client's death has been reported to the bank before we have confirmed the death notification.

## Consequences

This should resolve the encountered issues and we should no longer see 500 errors in place of validation. However, close
monitoring of this should continue until we are satisfied that Allpay have resolved the underlying issues.
