# Windows

## Focus

The focused window has the `border-focused` colour and gets the keyboard.

* **Hovering** focuses: when the pointer moves onto a window, that window takes focus. A window that slides under a still pointer, because the layout changed, doesn't, and neither does a small movement over it: move off it and back on, or click it.
* **Clicking** focuses a window and raises it if it floats.
* **Keys** move focus too: Mod+j and Mod+k within a monitor, Mod+comma and Mod+period between monitors.
* **Closing** a window gives focus back to the window focused before it on that monitor.
* **New windows** take focus when they open where you're looking. A window that a rule sends to a hidden tag or another monitor opens there without taking focus.
* **A fullscreen window** keeps focus: Mod+j and Mod+k don't move away from it, and a window that opens behind it gets focus once it's no longer in the way. See [Fullscreen](#fullscreen).

stream never moves the pointer for you.

Launchers and other overlays take the keyboard while they're open and give it back when they close. Clicking a window takes the keyboard back from an overlay that doesn't insist on it. After you unlock the session, you can type straight away in the focused window unless an overlay still has the keyboard.

## The mouse

Hold Mod and use the pointer:

| | Floating window | Tiled window |
|-|-----------------|--------------|
| Mod+left drag | Moves it. Its edges snap to the screen's edges when close. | Moves it to another place in the layout: the windows it passes shift to make room. |
| Mod+right drag | Resizes it from the corner nearest the pointer; the opposite corner stays put. | Drags the nearest divider: the one between the columns, or the one between two windows in a column. This works from the gap between windows too. |
| Mod+middle click | Tiles it. | Floats it. |

A drag acts on the window under the pointer and focuses it first. Dragging a floating window onto another monitor moves it to that monitor.

Programs that draw their own title bar can be moved and resized by it, as usual, while they float. Tiled windows stay where the layout puts them, at the size it gives them: a program that resizes itself, as some X11 games do when they start, is put back to its tile once. If it asks for its own size again, it keeps it.

## Floating windows

A window floats when:

* it's a dialog, which opens centred over the window it belongs to, or on the monitor if that window isn't showing;
* it has a fixed size, as some utilities and games do;
* a rule says `float`;
* you float it with Mod+Shift+space or Mod+middle click;
* its tag uses the floating layout.

Floating windows stay above tiled ones, and the last one clicked or opened is on top. A floating window with no place yet opens centred on its monitor. A tiled window you float stays where it was, at its tiled size, until you move it.

## Fullscreen

A program can ask to go fullscreen, as a video player does, and Mod+Shift+f toggles it for the focused window. A fullscreen window fills its whole monitor, above the other windows. If several are fullscreen there, the one focused last shows.

The window that shows fullscreen has the focus on its monitor, so what you type never goes to a window you can't see:

* **A new window** opens behind it, and gets the focus once you leave fullscreen or close the fullscreen window. If the new one asks to go fullscreen itself, as a game does, it shows on top.
* **A dialog** of the fullscreen window ends fullscreen, since it needs an answer.
* **Calling a scratchpad** ends fullscreen too.
* **Launchers, lock screens and screenshot tools** that draw an overlay aren't windows: they show above it, and it stays fullscreen.

A program can name the monitor to go fullscreen on, as mpv does with `--fs-screen`. Its window moves to that monitor, and stays there afterwards. A window that has only just opened goes fullscreen where it is instead, since many games name the first monitor when they start; use a [rule](#rules) with `monitor` to open a program on a particular one.

## Borders and title bars

stream asks every program to leave out its title bar, so windows show only a border. Some programs draw one anyway.

## Rules

Rules ([syntax](configuration.md#rules)) apply once, when a window opens:

* `float` and `tile` decide whether it floats.
* `tag` opens it on other tags, and `monitor` on another monitor. It doesn't take focus there.
* Every matching rule applies in order, so a later rule can override an earlier one.

To find a window's app-id and title, focus it and run `streamctl watch`: the focused monitor's `app_id` and `title` are the focused window's.

## Scratchpads

A scratchpad ([syntax](configuration.md#scratchpads)) is a window you call up and put away with one key, such as a terminal on Super+Return.

* **The first press** starts its command. The window opens floating, centred on the focused monitor.
* **Later presses** hide it, or show it again, over the tags you're viewing on the focused monitor, focused and on top.
* **Hiding it** gives focus back to the window you were using.

The scratchpad is the first window with its app-id, also when you add the scratchpad to the config while its program is open: after a reload, that window stays where it is until you press the key. Close it and the next press starts a new one. Rules don't apply to it.
