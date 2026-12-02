Added minor

- **Firestore console delete.** The Firestore console page now offers a Delete document action for the selected document — a Delete button in the detail column, backed by the new `DELETE /console/api/firestore/document` endpoint, which removes the document, shows an inline outcome message, and refreshes the document list. Closes #611.
