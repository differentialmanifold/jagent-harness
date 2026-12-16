# Documentation for feature changes

When a change affects what a user, operator or API client does or sees, update the relevant documentation in the same change. Follow the [documentation map and checklist](CONTRIBUTING.md#where-documentation-belongs). Keep existing translations aligned and describe planned features separately from working ones.

Run `node --test scripts/lib/docs.test.mts` from the repository root and verify the affected workflow against the implementation. Internal changes with no observable effect need no documentation edits.
