Fixed patch
- **Factory stops a job that always runs too long.** The second time-limit stop for the same issue and role now counts as a failed attempt. Before, a time-limit stop never counted, so a job that always ran past 150 minutes kept its slot for ever. Set the number of stops with `FACTORY_LIMIT_STOPS`.
