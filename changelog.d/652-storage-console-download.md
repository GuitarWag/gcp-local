Added minor

- **Storage console download.** The Cloud Storage page has a Download button next to the preview that saves the full object body untruncated — the preview caps at 8 KiB, the download streams the whole thing from GET /console/api/storage/download with the stored Content-Type and a Content-Disposition attachment header. Closes #652.
