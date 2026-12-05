# The next 30 days

This plan is written from what the pilot says, not from the earlier roadmap. Until at least one real user has run the beta on their own devices for a week, it is a template and the gate refuses to tag.

## What the pilot said

{{PILOT_FEEDBACK}}

## How to decide what goes in

1. **Data loss or divergence reports first.** Anything that lost or split a user's data outranks every feature. Fix it, add a test that fails without the fix, and ship a beta.2.
2. **Install and upgrade pain second.** If the first install took more than ten minutes or needed help from us, that is the bug.
3. **Then the thing users asked for most**, once. One request from one person is a lead, not a plan.
4. **Open limits that bit someone** (see [known issues](known-issues.md)): arm64, clock and network faults, long fuzzing, an outside review.

