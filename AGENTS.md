# Documentation for feature changes

When a change affects what a user, operator or API client does or sees, update the relevant documentation in the same change. Follow the [documentation map and checklist](CONTRIBUTING.md#where-documentation-belongs). Keep existing translations aligned and describe planned features separately from working ones.

Run `node --test scripts/lib/docs.test.mts` from the repository root and verify the affected workflow against the implementation. Internal changes with no observable effect need no documentation edits.

# Release impact

After making changes, run `node scripts/check-release.mts impact` from the repository root. Summarize what needs updating or review and explicitly state the npm Runner and TestFlight results. The report covers all changes since each release, including earlier work in the checkout. Follow [Releasing](docs/releasing.md#check-release-impact) for release tags. Publish or upload only when requested.
