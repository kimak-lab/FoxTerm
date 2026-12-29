# Notifications

FoxTerm shows a desktop notification when a Claude Code or Codex session needs you and you are not looking at it. Choose what you are told about under **Settings > Notifications**. **Send a test** shows one right away.

> [!NOTE]
> So far, only automatic tests have checked the notifications, on Linux with a stand-in for the notification service. Nobody has tried them on a real desktop yet, and nothing has been tested on Windows.

## What you are told about

| Choice | When |
|---|---|
| needs permission | A session waits for a permission. This includes the questions of Codex |
| asks a question | Claude Code asks you something |
| wants to send | An agent wants to submit a prompt, and FoxTerm asks you to confirm |
| has finished | A turn that took longer than 10 seconds has ended, and you sent its prompt, not an agent |
| has failed | A turn ended with an error that Claude Code reports, or Claude Code or Codex exited with an error that you did not cause by closing it |

- There is no notification for a terminal that you are looking at: the window of FoxTerm has the focus, and the terminal is on screen, not scrolled out of sight, behind a maximized one, or behind **Settings**.
- FoxTerm waits a second first. What is answered by then is not told.
- More than three terminals within five seconds share one notification, such as "4 sessions need you". Its number is not lowered when only some of them are answered. It goes once all of them are.
- Shells give no notifications.
- A click brings up the window and shows the terminal. It never answers anything. A click on a shared notification only brings up the window, and after FoxTerm has restarted, an older notification no longer leads to its terminal. How far a click brings the window forward is up to your system.

## Sessions on other computers

The Claude Code and Codex sessions of the computers that you [use from this one](remote-access.md) give notifications here too, with the same choices and rules. Such a notification names the computer, as in "Claude Code on desktop".

For each computer, choose under **Other computers** in **Settings > Notifications** which of its sessions you are told about:

| Choice | Sessions |
|---|---|
| All sessions | All of them. This is the default |
| Only sessions my agents opened | Those that an agent has opened there from another of your computers, such as this one |
| Off | None |

- There are only notifications while the computer is connected. When the connection is lost, its notifications are taken away, if the system can. After it is back, you are told about a session that still waits for you only if you were not told before, so a notification that was taken away does not come back.
- What has finished or failed before FoxTerm on this computer first saw the terminal is not told. A turn that has finished or failed while the connection was lost is told once it is back.
- After a lost connection, a new permission or question is told if a turn has ended there meanwhile. One that replaced an earlier one within the same turn may not be.
- A computer with an earlier version of FoxTerm does not say how a turn ended, so it gives no **has finished** or **has failed**.
- The computer that the session is on tells you too, because it does not know where you are. To get only one notification, choose **Off** here, or turn notifications off there.
- **Show details** on this computer also applies to the sessions of other computers.

## Mute a project

Right-click a project in the sidebar, or press **Shift+F10** or the menu key on it, and choose **Mute notifications**. A muted project gives no notifications, and the others still do. It has a crossed-out bell in the sidebar, and its sessions still show there and in the title of the window that they wait for you.

To turn them on again, choose **Unmute notifications** in the same menu, or **Unmute** under **Muted projects** in **Settings > Notifications**. A project stays muted after a restart and after a rename, until you remove it, or the computer that it is on. Muting applies only to the computer that you do it on: a project of another computer that you mute here is not muted there.

## Two notifications for one thing

Your own hooks and settings also apply in FoxTerm, so a notification hook of yours runs next to the notifications of FoxTerm. FoxTerm does not change or turn off your hooks.

To get only the notification of FoxTerm, let your hook stop inside FoxTerm. Every Claude Code and Codex session that FoxTerm opens has the environment variable `FOXTERM_CHILD`. Your hook still runs as before in a session outside FoxTerm, and in a CLI that you start yourself in a shell terminal of FoxTerm.

These examples were run on Linux, the PowerShell ones with PowerShell 7. None of them has been run on Windows.

### Claude Code

Type `/hooks` in Claude Code to see your hooks and the file that each one is in. The ones that notify you are usually under `Notification` and `Stop`.

Put the guard in front of the command of each of these. `notify-send` and `notify.ps1` below stand for your own command.

In a shell, which Claude Code uses on Linux, and on Windows if Git Bash is installed:

```json
{
  "hooks": {
    "Notification": [
      {
        "hooks": [
          {
            "type": "command",
            "command": "[ -n \"$FOXTERM_CHILD\" ] && exit 0; notify-send \"Claude Code\" \"Needs you\""
          }
        ]
      }
    ]
  }
}
```

In PowerShell, for a hook with `"shell": "powershell"`:

```json
{
  "hooks": {
    "Notification": [
      {
        "hooks": [
          {
            "type": "command",
            "shell": "powershell",
            "command": "if ($env:FOXTERM_CHILD) { exit 0 }; & \"$env:USERPROFILE\\notify.ps1\""
          }
        ]
      }
    ]
  }
}
```

If your hook runs a script, you can put the guard at its start instead. In a shell script:

```sh
[ -n "$FOXTERM_CHILD" ] && exit 0
```

In a PowerShell script, after `param()` if it has one:

```powershell
if ($env:FOXTERM_CHILD) { exit 0 }
```

A hook with `args` runs without a shell, so its guard has to be in the script.

### Codex

Your `notify` command is in `~/.codex/config.toml`. It is a list of arguments, not a shell line, so the guard needs a shell of its own:

```toml
notify = ["sh", "-c", '[ -n "$FOXTERM_CHILD" ] && exit 0; notify-send Codex "Turn complete"', "sh"]
```

The `"sh"` at the end is needed: with it, the data that Codex passes is `$1` in your command.

With PowerShell, run a script, and put the PowerShell guard above at its start:

```toml
notify = ["pwsh", "-NoProfile", "-File", 'C:\Scripts\notify.ps1']
```

Codex hooks get `FOXTERM_CHILD` too, but the guard has only been tried with `notify`.

### Check it

1. If Claude Code or Codex is running, start it again, so that it reads the change.
2. In a terminal in FoxTerm, ask for something that your hook notifies about, then switch to another window. Only the notification of FoxTerm appears. For **has finished**, the turn has to take longer than 10 seconds.
3. Do the same in a session outside FoxTerm. Your own notification appears as before.

### Before you add the guard

- Only add it to hooks that notify you. A hook that does other work, such as formatting or checking, would stop doing it in FoxTerm.
- A guarded hook is silent in every Claude Code and Codex session of FoxTerm, also when FoxTerm tells you nothing: notifications are off, the kind is off, or the turn was short or sent by an agent.
- FoxTerm starts Codex with `--no-daemon`, so that `notify` gets the variables of the session. A shared Codex background server that was started from inside an AI session of FoxTerm also has `FOXTERM_CHILD`, and keeps your `notify` silent for Codex outside FoxTerm that uses it.

## Privacy

Others can read a notification on your screen, maybe also when it is locked, and your system can keep it in its history.

- By default, a notification has the kind of event, the names of the project and the terminal, whether it is Claude Code or Codex, and the name of the computer if it is another one. It has no prompt, answer, command, or path.
- **Show details, such as the command or the answer** adds the command that needs permission, or the start of the answer of a finished turn, up to 200 characters. It is off by default. Turning it off does not change notifications that are already shown.
- Which terminal a notification is about stays in FoxTerm, and is not given to the system.

## Troubleshooting

If no notification appears:

1. Choose **Send a test** under **Settings > Notifications**. If FoxTerm knows why notifications cannot be shown, the reason is at the top of the page.
2. Check that **Show desktop notifications** and the kind that you expect are on, and that the project is not [muted](#mute-a-project).
3. Check the rules [above](#what-you-are-told-about). For example, you are not told about a terminal that you are looking at, or about a short turn.
4. For Codex, **has finished** needs the hooks of FoxTerm: approve them with `/hooks` in Codex. Without its `Interrupt` hook, an interrupted turn may be reported as finished too.

### Linux

- FoxTerm needs a D-Bus session bus and a notification service, which most desktops have. Without them, **Settings** says `no D-Bus session bus` or `no notification service`.
- **Do Not Disturb** hides notifications.
- **Play a sound** asks the notification service for a sound. Not every service plays one.
- FoxTerm takes a notification away once it is answered or you look at the terminal.
- The notification library creates the folder `~/.config/FoxTerm`, next to the folder `~/.config/foxterm` of the app, also while notifications are off.

### Windows

- Check that the notification and **Do not disturb** settings of Windows allow notifications.
- A notification cannot be taken away, so old ones stay in the notification center. A click on one does not answer anything.
- What happens on a click after FoxTerm was quit has not been tested.

The notification libraries write the following for your user, also while notifications are off. This is read from their code, and has not been checked on a Windows computer.

| Place | What |
|---|---|
| `HKCU\Software\Classes\AppUserModelId\FoxTerm` | The name and icon for notifications, and the ID of the key below in `CustomActivator` |
| `HKCU\Software\Classes\CLSID\{ID}\LocalServer32` | The program that a click starts. It is written again each time FoxTerm starts |
| `HKCU\Software\Classes\CLSID\{0F82E845-CB89-4039-BDBF-67CA33254C76}\LocalServer32` | A key of the notification library that other programs can use too. It is only written if it is empty |
| `HKCU\SOFTWARE\FoxTerm\NotificationCategories` | Written when FoxTerm quits |
| `%TEMP%\FoxTerm{ID}.png` | The icon of a notification |

If you delete these by hand, delete the third one only if it points to `foxterm.exe`.
