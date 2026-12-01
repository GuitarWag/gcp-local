Changed patch

- **Policy ratchet exceptions.** `scripts/ci/policy.sh` now reads `scripts/ci/policy-exceptions.txt` from the PR. An entry names a ratchet and the review round that adjudicated its growth. The script reports the exception instead of a failure. Ratchets only; hard policy failures never qualify. Closes #472.
