Changed patch

- **Policy ratchet exceptions.** `scripts/ci/policy.sh` now reads `scripts/ci/policy-exceptions.txt` from the PR. Every line in the file is validated at the start of the run: empty lines are ignored, a missing file is zero entries, and each malformed, unknown or duplicated entry fails the run with one `policy: FAIL` line. A clean entry exempts a review-adjudicated ratchet growth, and the script reports `policy: exception: <name> <before> -> <now> (<reference>)` instead of a failure. Ratchets only; hard policy failures never qualify. Closes #472.
