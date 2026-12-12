# FontLens user guide

English · [简体中文](USER.zh-CN.md)

## Browse fonts

On first launch, FontLens uses Simplified Chinese if Chinese is the first preferred language in Windows, and English otherwise. Click **English** or **中文** at the bottom of the sidebar to switch immediately. FontLens restores your choice on the next launch.

Choose **All fonts** or **System fonts** in the sidebar. FontLens uses DirectWrite to enumerate system fonts, including fonts installed for the current user. Click **Add folder** to scan a folder and its subfolders, or right-click **Custom folders** to find the same action. The folder tree shows the number of fonts next to each node. Expand a folder to browse its children, or select it to list the faces in that folder and its subfolders. Use **Remove folder** from the context menu to remove a source from the index. The font files stay on disk.

Added root folders have a solid folder icon with a house symbol and a bold label, with the full path below. Subfolders have an outlined icon. To change a root folder's label, right-click it, choose **Rename…**, enter a display name, and click **Save** or press Enter. FontLens saves the label and continues to use the original folder path.

The middle button at the bottom of the sidebar shows the current theme. Click it to cycle through the system, light, and dark themes. FontLens restores the selected theme on the next launch.

The menu button to the left of the search box hides or shows the sidebar. Drag the dividers to resize the sidebar, font list, or details pane. You can also resize the two panes on the **Character set support** page. FontLens restores those widths and the font list's column widths on the next launch.

Each row in the font list represents a font face. Within the current folder and format filter, FontLens shows the first face found for each full name, ignoring case and surrounding whitespace. Weights and styles with distinct full names appear separately. The sidebar counts distinct full names within each source or folder.

The **Name** column shows one name per row. It uses the Simplified Chinese family name, another Chinese family name, a family name in another language, the full name, or the file name, in that order of preference. Hover over the name to see the full name and file format. The list starts in ascending order by displayed name. Faces with the same displayed name sort naturally by full name, so W2 comes before W10. Click **Name** to cycle through ascending, descending, and original order. Each change scrolls back to the top.

The **Preview** column draws the family name using the exact face, with a preference for the English name followed by the Simplified Chinese name. Use the preview toolbar to adjust the font size. Missing glyphs appear as blanks.

Search matches the full name, family names recorded in the font in any language, and the file name. It accepts partial names, ignores case, and accepts file names with extensions. Use the format menu to filter by file type. If the list has no matches, click **Clear filters** to clear both the search text and format filter. Sidebar counts show the totals for each folder regardless of the filters.

Right-click a font row for these actions.

- **Copy family name** copies the name used in the preview column when the font supplies one.
- **Copy font file** lets you paste the original file into a target folder in File Explorer. For TTC and OTC files, this copies the entire collection.
- **Show font in File Explorer** opens the containing folder and selects the font file. It also works for system fonts.

Check 2–4 faces and click **Compare** to preview them side by side with the same text. The comparison and browser share the text, preset, size, and line spacing. Click **Back to browser** to return to the previous filters and selection.

Choose a preset and edit its text in the input field, or select **Custom** to use a separate sample. The default custom text follows the interface language. Switching languages preserves your edits. Click **Reset text** to restore the default for the current preset or custom sample. FontLens restores the selected preset, edits for each preset, and custom text on the next launch. Built-in samples are single lines that wrap to fit the preview. See [Preview text sources](PREVIEW_TEXTS.md) for credits.

## Inspect font details

Select a face to see its full name, family name, sample, style, format, face number in the collection, glyph count, and count of mapped Unicode code points. Expand **File information** for the path, file size, modification time, PostScript name, and selected `cmap`. Scroll down for name records and the table directory. Each table shows its length, offset, and recorded checksum. Select a table to page through its raw bytes in hexadecimal. FontLens reads TTF, OTF, TTC, OTC, WOFF, and WOFF2 by face. It unpacks Web fonts in memory and shows offsets into the unpacked data.

For variable fonts, FontLens shows named instances and axis ranges. Choose an instance, drag an axis slider, or enter a value to update the family-name, details, and comparison previews. Click **Reset axes** to restore the font's declared default coordinates.

**Character set coverage** shows the covered count, total count, percentage, and missing count for GB2312, GBK, Big5, all three GB18030-2022 levels, the 2013 Table of General Standard Chinese Characters and its three levels, HKSCS-2016, JIS X 0208/0213, KS X 1001, and the complete set of modern Hangul syllables. GB18030 level 3 includes the 2024 amendment. FontLens counts code points that map to a nonzero glyph ID in the selected Unicode `cmap`. See [Built-in character sets](CHARSETS.md) for versions, totals, and sources.

Cards in the details pane show coverage and missing character counts. Switch to Unicode 17.0 blocks, search by name, or check **Missing only** to hide entries with full coverage. Open **Character set support** to view character sets and blocks side by side. Both views share the search text and missing character filter. Block totals count assigned characters. Private-use areas appear separately.

In the details pane or **Character set support**, drag anywhere on a character set card with a six-dot handle. Dropping it saves the order in both views and keeps it across restarts. When a filter is active, only visible cards move. Hidden sets keep their positions. Unicode blocks have a fixed order.

You can also choose **Reorder character sets** in **Character set support**, move built-in or imported sets with the arrows, and click **Save**. Choose **Reset order** and save to restore the default order starting with GB2312, GBK, and Big5.

On the **Character set support** page, click **Import UTF-8 character set** to choose a UTF-8 text file or a character list with YAML front matter. FontLens deduplicates code points and reports an error if the declared `count` differs from the resulting total. It saves imported sets in local settings and recalculates coverage for the selected face.

## Local data

FontLens reads font files and keeps its own data under `%LocalAppData%\FontLens\`. It saves source folders, the current scope, expanded folders, and imported character sets in `settings.json`. The SQLite font index and coverage cache live in `index.db`. Browsing and coverage work offline.
