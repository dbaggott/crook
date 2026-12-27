# The web app

`crook serve` also serves a web page that shows the cards of all your machines in one queue: on an iPhone, as an app on the Home Screen, and on a computer in any current browser, with Herdr or without. It costs nothing and needs no Apple account, app store or Firebase project.

> **Experimental on iPhone:** it has been tested in Chrome on a Mac, not yet on a real iPhone. Please [report](https://github.com/dbaggott/crook/issues) how it goes, above all whether notifications keep coming after days on the Home Screen.

## Setting up

1. Install [Tailscale](https://tailscale.com) on each machine and on your phone or computer, all in one tailnet. Then run `crook setup --phone` on each machine and follow any `TODO` it prints. On Linux, see also the [server notes](android-app.md#linux-server-notes). The Android app is not needed.
2. With several machines, introduce the one whose page you will open to each of the others with [`crook peer`](android-app.md#peering). The page shows its own machine and that machine's peers. Pick one that is usually awake: the page opens from a copy while it sleeps, but finds new peers only from it.
3. Open `https://<machine-tailnet-name>:8738`, which `crook setup --phone` prints.
4. **On an iPhone or iPad** (iOS 16.4 or later), open it in Safari, tap **Share**, then **Add to Home Screen**, and open Crook from there. Safari gives notifications to Home Screen apps alone.
5. Open **Settings** and turn on **Notify me when an agent needs me**.

### In a window of its own

On a computer, install the page as an app to have it in a window without tabs or an address bar, which you can put beside your terminal or editor: in Chrome or Edge with **Install** in the address bar, or in **Settings** on the page; in Safari on a Mac with **File**, then **Add to Dock**. A browser can't keep such a window above the others, but it can pop the page out to one that is.

### Above your other windows

On a computer, in Chrome or Edge, or in Firefox 151 or later, press the pop-out icon at the top right of the **Inbox**, or **Pop out** in **Settings**. Crook moves to a small window that stays above the others, with all its tabs and what you typed. Close that window, or press **Bring it back here** on the page, to have it back. It lasts only while the page it came from is open, and a browser opens it only when you press. Safari has no such window.

## Using it

The page is laid out as the Android app is, with the same tabs, **Inbox**, **Machines**, **Assistant** and **Settings**. Each card's icons are beside its title: ⋮ for reactions and what crook read, **Context**, **Snooze** and **Dismiss**. In a wide window, the tabs are at the left, and what the agent said is open beside its question; the **Context** icon closes it.

The page reads the cards every few seconds while you look at it. Buttons, answers, merges, reactions and snoozes work as in [Using crook](usage.md). **Jump** is missing, since a browser can't show a terminal. Snoozes and reactions shown stay in that browser, and so does what you typed but did not send, until you do.

* **Notifications** come once for each new request, from each machine itself, through your browser maker's push service (Apple's on an iPhone), which can see when but not what. They have no buttons: tap one to open its card. A notification whose card was settled elsewhere stays until you open the page. If the machine that sent one is asleep by then, the notification stays until the machine answers, and one you tapped leaves a note on the page instead.
* **Also when it can wait** is on to start with. Turn it off to be notified only of agents that need you: not of one that finished, has a pull request ready to merge, or is at its usage limit. Those cards still show on the page. An agent that stopped without saying what it needs still notifies. A machine whose crook is too old for this notifies of everything, and the page names it.
* **A machine that is asleep** when you open the page has the cards it had when the page last read it, within a few seconds. They are dimmed, with that time and their buttons off, until it answers. A card that came after that time is not among them, though its notification, or the note that one leaves, still says that it waits. The browser keeps each machine's last cards for this, until the machine is removed.
* **Snooze** puts a card away for a while or until 9 in the morning. **Snoozed**, beneath the cards, says when each returns and can wake it now. A card that returns sends no notification: with the page closed, you see it when you next open the page.
* **Quiet while I'm at a computer** holds notifications until every Mac you use has been idle for 5 minutes or is locked, and sends only those whose cards still wait. It starts on for a phone and off for a computer. Linux machines don't report whether you are at them.
* **Removing it:** turn notifications off before you delete the app or unpair a machine. A machine that finds the app gone stops sending to it.

## Your machines

The machines above the cards each have a mark: ✓ answered, … connecting, ! up but not giving all its cards, or none, ○ not reached. Press them, or the tab, for **Machines**, which shows when each last answered and its crook's version, and has a button to try it at once. For one that fails it says what is likely wrong and what to do:

* **It is up, but its crook does not answer this page:** something answers there. Its crook may be too old for the web app, its server stopped, or the two machines not paired on both sides. A browser can't tell which.
* **Nothing answers there:** it is asleep, off Tailscale, or its server was never set up.
* **No machine answers:** the trouble is likely on the device you are holding.

**Machines** also has the commands to add a machine or remove one.

## Compared with the Android app

It can't tell as exactly why a machine fails, or whether you are at one. It has no answers from the notification, no notification when a snooze ends, no snooze until a time you pick, swipes, silent notifications or choice of sound, settings for each machine, or setting for how long counts as away.

## Who can use it

Only your own Tailscale login gets the page or its cards. Another machine takes requests from the page only when the page's machine is its peer. Pairing machines therefore lets a page from either act on both, which any program on a machine signed in to Tailscale as you could do before. The rules are in [`ARCHITECTURE.md`](../ARCHITECTURE.md), "The press model".
