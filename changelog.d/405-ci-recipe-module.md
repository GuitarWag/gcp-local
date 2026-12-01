Added minor
- **CI recipe module.** A new standalone Go module tests/ci-recipe with one
  scenario test per service env var in the README CI recipe (Storage, Pub/Sub,
  Firestore), driving the Bluepeak Robotics order dispatch app with the real
  SDK clients and no mocks.
