Changed patch
- **Factory: no new jobs when free memory is low.** The orchestrator starts no new job or team while free memory is under `FACTORY_MIN_FREE_MEM` percent (default 20).
