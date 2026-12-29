# Monitors

stream handles several monitors the way dwm does: each monitor has its own nine tags, layouts and gap, and shows its own windows.

## The focused monitor

One monitor is focused at a time. New windows open on it, and commands such as `view` or `layout` act on it.

* Moving the pointer onto a monitor focuses it, even over an empty part of it.
* Mod+comma and Mod+period focus the previous or next monitor. Monitors are ordered left to right, then top to bottom, and the order wraps around.
* Clicking or focusing a window focuses its monitor.

Bars rely on this: to click a monitor's bar, the pointer has to be on that monitor, which focuses it, so the tag you click changes there. See [Bars](bars.md).

## Moving windows between monitors

Mod+Shift+comma and Mod+Shift+period send the focused window to the previous or next monitor. It lands on that monitor's shown tags as its master, so it's visible right away. A floating window keeps its place relative to the monitor.

Dragging a floating window across with Mod+left drag moves it too. To open a program on a particular monitor every time, use a rule with `monitor`, naming the monitor by its output name:

```
rule -app-id firefox monitor DP-1
```

`streamctl watch` lists the output names of the connected monitors.

## Unplugging and plugging in

When a monitor is unplugged, its windows move to another monitor, onto that monitor's shown tags, so none are lost or hidden. Floating windows keep their place relative to the monitor, and a scratchpad that's put away stays put away.

stream remembers each monitor by its output name. When one is plugged back in, it gets back its tags, the layout of each tag and its gap. The windows that had to move go back as well, to the tags and the place they had there, and the focus goes along if one of them has it and its tag is shown there. A fullscreen window that only had the focus because it covered the one you were in gives it back. A fullscreen window you opened after that, such as a game, keeps it. A window you've sent to another monitor or put on other tags in the meantime stays there.

## Switching VTs

When you switch to another virtual terminal (Ctrl+Alt+F1 and so on), river disconnects every monitor until you come back. With nowhere to move the windows, stream sets them aside. When the monitors return, each window goes back to its monitor, with its tags and its place in the layout. The same happens when you swap your only monitor for another one. Windows whose monitor doesn't return go to the focused one, onto its shown tags and after its own windows.
