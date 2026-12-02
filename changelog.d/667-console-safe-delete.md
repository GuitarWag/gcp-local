Added minor

- **Console safe delete pattern.** Every destructive button on the console pages uses one shared red-outline style, stays disabled until an item is selected, and confirms by naming the item — storage object, firestore document, workflow, task, IAM account and key — before the delete runs; success shows a short message and refreshes the list. Closes #667.
