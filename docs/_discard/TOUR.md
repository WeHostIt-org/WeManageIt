# Guided tour

The tour shows the main pages one after the other, with a sentence about each. It takes about two minutes.

> **Off by default.** This tour's panel is to be replaced by the Onboarding tour engine when it merges. Only its steps, `web/src/modules/tour/steps.ts`, stay. Until then it appears only when Core runs with `WMI_GUIDED_TOUR=on` in its environment.

## Take it

With the setting on, open the **Appearance** menu in the top bar and choose **Take The Tour** under **Help**. In the read-only demo and in [sample data](../SAMPLE-DATA.md), the button is in the banner too.

The tour never starts by itself and changes nothing. It skips pages you do not have.

## Move through it

- **Next** and **Back** open the next or the previous page.
- **Leave Tour** or the Escape key ends it at any step.
- The page behind stays usable, so you can look around before you go on.

With a keyboard or a screen reader, each step moves the focus to its title. When the tour ends, the focus goes back to where you started it.

To see each page with something on it, open [sample data](../SAMPLE-DATA.md) first.
