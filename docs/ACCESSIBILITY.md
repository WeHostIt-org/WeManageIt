# Help and accessibility

Two controls in the header, on every page, decide how much the app explains and how it looks and moves: **Help** and **Accessibility**. In the [new header](WORKSPACE-SWITCHER.md) they are **Help → Show Explanations** and **Accessibility** in your account menu, which is also at the foot of the workspace switcher; the rest of this page describes the classic header's two buttons, which do the same. When the header has no room for their names they show as icons; hover over one to see its name.

## The header

The header stays on one row at every screen size. As the window narrows, its items make room in this order: the "Workspace area" label goes; Quick Access, Help and Accessibility show their icons only; then Add Environment and the update notice; long workspace and tenant names end in "…" (hover over them, or use a screen reader, for the full name); search becomes a button with a magnifying glass (`/` and Ctrl+K still open it); the tenant switcher shows its building icon; then Help and the Wiki, and after them Quick Access and Add Environment, move into the **More** menu (the button with three dots); on a phone the workspace name and the tenant switcher go into icons and **More** too. Accessibility, notifications and your account always stay in the header. Only with the largest text on the narrowest phones does the header take a second row rather than run off the screen.

## Help

Pages show their controls, data and warnings, and leave the explanations out. Choose **Help** in the header to show the explanations on every page: what a section is for, how a setting works, and tips. Choose it again to hide them. The choice is kept in this browser until you change it.

### Help for one item

While Help is off, a small question mark in a circle stands beside each heading, field label or sentence that has an explanation, always to the right of its words, in line with them (with the first line of a label or a title that wraps) and the same small gap away, at every text size: at the end of a checkbox's label, in the name of a group of options (never among its buttons), beside the name of an item in a menu or a list (never under it), and in the card's heading for a note that stands on its own. When a heading or label has more than one explanation, its one question mark shows them all. Choose it to read that one explanation in a small box beside it, without turning Help on for the whole page. The box ends with **Open the Guide**, which opens the guide for that item in the Wiki, at its section where it has one.

- One box is open at a time: opening another closes the first.
- **Escape**, or a click or tap anywhere else, closes it. **Escape** puts the cursor back on the question mark.
- With the keyboard, move to the question mark and press **Enter** or **Space**. The box takes the cursor, so a screen reader reads it out; **Tab** moves to **Open the Guide**, and **Tab** again closes the box and carries on through the page.
- A screen reader names each question mark after its item, such as "Help: Forwarding To Syslog And SIEM". A field's explanation is still read as the field's description, whether Help is on or off.
- Beside a page's title the question mark is larger and filled. It opens the title's explanation, or, where the page has none (or Help is on), goes straight to the page's guide.
- In a dialog, a menu, a pop-up panel, a drawer or the workspace switcher, the box opens over it, and reading it leaves that open. Choosing the question mark beside a menu item opens the help, not the item. **Escape** closes only the box: press it again to close the dialog or menu.
- On a narrow screen the box stays inside the screen, and it opens beside, above or below the question mark so it covers the item as little as it can. It does not cover the header at the top of the page when there is room below.

While Help is on, every explanation is already on the page, so the question marks are hidden.

Some text always shows, whatever Help is set to:

- Warnings about what an action does, such as deleting data, exposing something publicly or ending sessions.
- Errors, status, empty lists, and what came of something you did, such as "Saved."
- Short hints a field needs, such as "One per line."
- Everything in a confirmation dialog.

The guide for each area is in [the Wiki](#the-wiki).

## The Wiki

**Help ? Docs and Wiki** in the header (the book icon in the classic header) opens the Wiki: this documentation, as it was when your release was built.

- **Home** has one search box, a card for each section with a line about it and its number of pages, and up to two shortcuts: **Help for the page you came from**, and **Pick up where you left off**, the last page read in this browser.
- **A section** lists its pages, each with its first sentence. The list on the left shows every section, with the pages of the open one; choosing another section opens that one instead.
- **A page** has its address at the top (Wiki, section, page), each part a link, and **On This Page** beside it, which follows you as you scroll. On a narrower screen **On This Page** folds out under the title. Each block of code has a **Copy** button, and the pages before and after are at the end.
- **A picture or diagram** in a page (a screenshot, an attached image, an image in a text) opens larger in a popup in the middle of the screen when you choose it; Escape, **Close** or a click beside it closes it. Icons, logos and pictures that are links or choices are left as they are. Scroll or pinch to zoom, drag to move it, or use the buttons and the +, −, 0 (fit) and arrow keys; **Full Screen** (F) fills the screen and Escape closes it. Pages in the Docs workspace do the same with their diagrams and images.
- **On a phone**, **Contents** opens the list of sections in a drawer. Escape, a tap outside it or choosing a page closes it.
- **Search** looks through every page and leads to the part that matched, with your words marked. Press `/` to reach the box from anywhere in the Wiki, Enter to open the best match and Escape to clear it.
- **Close Wiki** returns to the page you came from.

Links to a page, a part of a page or a section can be copied from the address bar and shared.

## Accessibility

Your time zone, date format, clock and first day of the week are in **Settings → Your Account → Date and Time** ([Date and time](DATE-TIME.md)).

The button at the top left of every page collapses the sidebar to a rail of icons, each with its name as a tooltip and accessible name; **Settings → Your Account → Sections** hides workspaces and pages you do not use ([Sidebar and sections](SECTIONS.md)).

Choose **Accessibility** in the header, in your account menu or at the foot of the workspace switcher to open the panel. It scrolls inside the window, with its Close button and **Reset** always in view, also after you resize or turn the screen or enlarge the text. Changes apply at once and are saved in this browser. **Reset** returns everything to the defaults, and **Open Account Settings** opens **Settings → Your Account → Appearance & Reading**, which also has a text size slider with eight steps.

| Section | Setting                 | Choices                                                                                                                                |
| ------- | ----------------------- | -------------------------------------------------------------------------------------------------------------------------------------- |
| Display | Colour Mode             | System, Light or Dark. System follows your device and is the default; a choice you make is kept.                                       |
| Display | Contrast                | System, Standard or High. System follows your device.                                                                                  |
| Display | Colour Vision           | Standard, Protan, Deutan, Tritan or Monochrome. Changes the colours used for status so they stay apart for that type of colour vision. |
| Text    | Size                    | Standard, Large or Largest.                                                                                                            |
| Text    | Bolder Text             | Makes regular text heavier.                                                                                                            |
| Text    | Easier-To-Read Font     | Uses Lexend Exa, a wider version of the app's typeface.                                                                                |
| Text    | Extra Reading Space     | More space between lines, letters and words. Code and terminals keep their alignment.                                                  |
| Text    | Underline Links         | On by default, so links do not rely on colour.                                                                                         |
| Spacing | Spacing                 | Compact, Comfortable or Roomy. Compact fits more on screen.                                                                            |
| Motion  | Motion                  | Minimal, Balanced or Full.                                                                                                             |
| Help    | Show Help Text on Pages | The same switch as the Help button.                                                                                                    |

### Clicks outside a dialog

A click outside a dialog closes it, like its Close button and `Esc`. When something in the dialog was changed, WeManageIt asks first: **Keep Editing** or **Discard Changes**. A dialog that shows a key, link or secret once stays open, because closing it would lose what it shows.

To keep every dialog open until it is closed with its button or `Esc`, open **Settings**, then **Appearance & Reading**, and turn off **Close dialogs with a click outside**. The choice is kept in this browser.

### Compact tables and charts

Tables use Comfortable rows unless you choose otherwise. A table with three rows or more has a **Compact Rows** button at the right end of its header: it brings that table's rows closer together, and pressing it again puts them back. Under a chart, **Compact Charts** makes every chart shorter. Both choices are kept for you in this browser, each table on its own, and leave the **Spacing** setting as it is.

**Show Data** under a chart lists its numbers in a table of its own, in a box that scrolls by itself. **Search** finds rows by any words in them, each column heading sorts, **From** and **To** keep a date and time range, and **Export CSV** saves the rows that show, in the order they show. Drag the bar under the table to change its height, or focus it and press the up and down arrow keys (with Shift for larger steps, Home and End for the smallest and largest). The height is kept for every chart in this browser.

A chart names its unit and when its last sample was taken.

### Status shapes

Status never relies on colour alone. Under **Colour Vision** the panel shows the shapes used with status colours: a filled circle for on, a diamond for caution, and a hollow circle for off or a problem. Status text also carries an icon and words.

### Motion

- **Minimal**: no movement. Changes are instant or a simple fade, and loading placeholders stand still.
- **Balanced**: short transitions, and backgrounds stay still. This is the default.
- **Full**: all motion, including the moving background on the sign-in page.

When your device asks for less motion, the app uses Minimal until you choose another setting here. Your choice then overrides the device.

### Typeface

The app is set in Lexend, which it serves itself, so it looks the same on every device. Tables use your system's own typeface instead, with digits of equal width, so columns of numbers line up and long names stay short; **Easier-To-Read Font** applies to tables too. Code and terminals use a monospaced font. No text is smaller than 12px at the Standard size, and all text grows with the Size setting.

### Messages and status

- Error, success and information boxes start with an icon: a blocked circle for an error, a check for success, and an "i" for information. Errors and successes also have a coloured border and tint, so you can tell them apart without relying on colour.
- An action you cannot use in a row's **Actions** menu stays in the menu, greyed out. You can still move to it with the keyboard, and a screen reader reads out why it is unavailable. Hover over it to see the reason.
- Screen readers hear when something you started is still loading after a second, when it has finished, and what a success or information box says when it appears. Errors are read out at once. While a dialog is open, these are announced inside it.
- The loading bar under the header waits about a third of a second before it shows, so fast pages do not flash it. Once shown, it stays for at least half a second.

### Settings

- A settings section says what it applies to: **This Browser**, **Your Account**, **This Workspace** (your own tenant, where an instance has several) or **Everyone on This Instance**. In [Work Settings](WORK.md#pages) it adds where in Work: every project, every service desk, or the projects an entry names.
- **Unsaved changes** shows in the section you changed, and goes when you save or put the value back. Screen readers announce it.
- Fields sit in one, two or three columns by the width of the page, and labels wrap instead of being cut off.
- The bar with the categories and the search stays at the top. A section you open from a link, and a field you reach with the keyboard, stop below it, also on a phone where the bar has two rows.

### Form errors

- A mistake in a form shows directly under the field it is about, with an error icon and the error colour, instead of in a box at the top of the form. A screen reader announces it once when it appears and reads it again when you move to the field, which is also marked as invalid.
- Fields are checked when you submit the form, and when you leave a field you have changed. Nothing you typed is cleared.
- When you submit a form with errors, the cursor moves to the first field that needs fixing. Changing that field removes its error.
- An error that is not about one field, such as a wrong username or password, or a server that cannot be reached, still shows above the form. When you press a button at the end of a long form and such an error is out of view, the page scrolls to it and the focus moves to it, so it is seen and read out.

### Keyboard, touch and screen readers

- The first Tab on any page reaches **Skip to Content**. A dialog keeps the focus inside while it is open, closes with Escape, and returns the focus to what opened it.
- Everything you can reorder by dragging also moves with buttons or a menu (**Move Up**, **Move Down** or **Move To**), so neither a drag nor a mouse is needed.
- When a page has more tabs than fit, a **More** button at the end of the row opens the tabs that are out of view, under their group's name. Press Enter or the down arrow to open it, the arrow keys to move, Enter to open a tab and Escape to close it.
- **Setup for This Page** names its state in words beside the icon, and each **Take Me There** says which step it opens.
- Small buttons, such as the actions in the notifications list, respond to taps and clicks across at least 24 by 24 pixels.
- Scrollbars are thin and match the theme. A row that scrolls sideways shows its scrollbar. In Windows high-contrast mode, scrollbars use the system's own.
- On a phone, the app keeps clear of the notch, the rounded corners and the home indicator.
- On a screen narrower than about 600 pixels, lists such as Containers and Users show each row as a card instead of a table you scroll sideways. The row's name is the card's title, every other column is on its own line with its column name, and the row's select box and actions stay on the card. Sorting is in the **Sort By** buttons above the cards, beside **Select All** where the list has one. Screen readers still read the list as a table. Wide data grids, such as logs, still scroll sideways inside their own box.
- On wider screens, lists fit the page instead of scrolling sideways: long names and paths wrap, and related values share one column, with the details under the main value in smaller text (a container's image under its name, its status and creation date under its state). Screen readers announce what each detail is ("Image: …"). A value cut short with an ellipsis shows in full when you point at it or Tab to it. Where a shared column was sortable, it has a sort button for each value.
- On a touch screen, the link icon beside each Wiki heading is always visible.
- The page footer is a separate landmark from the main content, so screen readers can jump past it.
- The [AI assistant](AI-ASSISTANT.md#the-floating-button)'s floating button opens and closes with Alt+Shift+A. Its panel does not block the page; Escape closes it and returns focus to the button. New replies and approval requests are announced, and the panel takes the screen's width on a phone.

### File Share

The File Share pages, both for signed-in Share Users and for public links, have the same **Help** and **Accessibility** buttons in their header. Your choices are shared with the main app in the same browser. Their question marks open the explanation without **Open the Guide**, since the Wiki is part of the main app.

## WeManageIt Desktop

The desktop app has the same **Help** switch and an **Accessibility** button in its top bar. Accessibility opens the desktop's **Appearance** page, described in [WeManageIt Desktop](DESKTOP.md#appearance), with these settings from the panel: Colour Mode, Contrast (Standard or High), Colour Vision, Text Size (Standard, Large or Largest), Bolder Text, Easier-To-Read Font, Spacing, Motion and Show Help Text on Pages, and **Reset**. They are saved on that computer.

Web pages shown inside the desktop app follow the desktop's colour mode, contrast, Help, Motion, Spacing, Colour Vision, Text Size, Bolder Text and Easier-To-Read Font, and change at once when you change them in the desktop.

While Help is off, the desktop's own pages show the question mark beside an item whose explanation is hidden, as described in [Help for one item](#help-for-one-item): the pop-up, **Open the Guide**, one open at a time, `Esc` and the "Help: " name work the same way.

In the desktop app's own forms, errors show under the field they are about, as described in [Form errors](#form-errors), and the keyboard moves to the first field to fix.

Not in the desktop app yet:

- **Extra Reading Space** and **Underline Links**.
- **Monochrome** greys the status colours only; the teal and pink accents keep their colour.
- **Contrast** has no System choice, and **Balanced** and **Full** motion look the same, as the desktop has no moving backgrounds.
