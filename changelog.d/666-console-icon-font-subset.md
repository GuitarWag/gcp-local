Fixed patch

- **Console icon font.** The vendored Material Symbols subset keeps only
  the icons the console renders. The shared list rows and the About panel
  use four icons outside that set (`chevron_right`, `content_copy`,
  `expand_more`, `open_in_new`), so those spots rendered the ligature name
  as raw text instead of the glyph. The subset now covers all 30 icon
  names, which also fixes the About panel toggle on the Pub/Sub page. Two
  more icons are now in the subset: the copy button success icon
  (`check`) and the About panel open toggle (`expand_less`).
