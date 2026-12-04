# fps00200

`fps00200` manages the Feintech FPS00200 USB fingerprint reader on Linux. It
enrolls, checks and deletes fingerprints from the command line. It talks to
the reader directly through the kernel's usbfs, so it needs no libfprint,
libusb or cgo.

The reader has a MicroarrayTechnology match-on-chip sensor (USB ID
`3274:8012`). It stores up to 30 fingerprints and does the matching itself.
Enrolling and matching were tested on a real FPS00200. Other readers with this
USB ID may work too.

## Install

```bash
go install github.com/mevdschee/fps00200/cmd/fps00200@latest
```

or run `make build` in a checkout.

### Permissions

USB devices are usually only writable by root. This udev rule gives the
logged-in user access to the reader:

```bash
fps00200 udev-rule | sudo tee /etc/udev/rules.d/70-fps00200.rules >/dev/null
sudo udevadm control --reload-rules && sudo udevadm trigger --subsystem-match=usb --attr-match=idVendor=3274 --action=add
```

Any program you run can then use the reader, and also delete or add
fingerprints.

## Usage

```bash
fps00200 info                     # the reader and how full it is
fps00200 enroll right-index       # touch the sensor 12 times
fps00200 list                     # slot numbers and names
fps00200 verify right-index       # is it this finger?
fps00200 identify                 # which finger is it?
fps00200 rename right-index work  # by name or slot number
fps00200 delete work
fps00200 clear                    # delete all fingerprints
```

You can also [use your finger for sudo](#use-your-finger-for-sudo).

A new reader can report that all 30 slots are in use. Run `fps00200 clear`
once to initialize it.

Results go to stdout, instructions to stderr. The exit status is 0 for a
match, 1 for no match and 2 for errors, so it can be used in scripts:

```bash
fps00200 verify right-index && echo "hello"
```

Waiting for a finger takes at most 30 seconds; change that with
`--timeout 1m`, or `--timeout 0` to wait forever. `--trace` shows the USB
packets.

### Maintenance

```bash
fps00200 notepad                  # 16 pages of 32 bytes of user memory
fps00200 write-notepad 0 "hello"
fps00200 calibrate
fps00200 factory-reset
fps00200 raw "1f 00"              # send any command
```

These commands are not used by the vendor's Linux driver and are untested.
A wrong raw command or a failed calibration may break the reader.

Everything that deletes data or can change the sensor asks you to type `YES`.
Scripts can skip the question with `--yes`.

## Use your finger for sudo

`fps00200 pam` lets `sudo` accept a finger instead of your password, through
the standard `pam_exec` module. Your password keeps working.

```
$ sudo id -u
Touch the fingerprint reader for sudo, or wait to type your password
0
```

**Not fully tested yet:** falling back to the password was tested with `sudo`
on Ubuntu 24.04 and a real reader, but accepting a finger through `sudo` was
not. The admin prompts of the desktop were not tested at all.

These steps are for Debian, Ubuntu and Linux Mint. Other distributions have
different files in `/etc/pam.d`.

### Before you start

Read [what it does not protect against](#what-it-does-not-protect-against).

Install the udev rule, enroll a finger and check that it matches:

```bash
fps00200 enroll right-index
fps00200 verify right-index
```

A mistake in the PAM configuration can lock you out of `sudo`. Open a second
terminal, run `sudo -s` in it and leave it open until everything works.

### Set it up

1. Install the program where only root can change it. It refuses to work from
   your home directory. From a checkout:

   ```bash
   make build
   sudo install -o root -g root -m 755 fps00200 /usr/local/bin/fps00200
   ```

   Or, after `go install`, use `"$(go env GOPATH)/bin/fps00200"` as the file to
   install.

2. Say which fingerprint is yours:

   ```bash
   echo "$USER: right-index" | sudo tee /etc/fps00200.users
   ```

3. Make a backup and add the helper to the configuration of `sudo`, above the
   line that asks for the password:

   ```bash
   sudo cp /etc/pam.d/sudo /root/pam-sudo.backup
   sudo sed -i '/^@include common-auth/i auth sufficient pam_exec.so quiet seteuid stdout /usr/local/bin/fps00200 pam' /etc/pam.d/sudo
   ```

   The file should now have these two lines, in this order:

   ```
   auth sufficient pam_exec.so quiet seteuid stdout /usr/local/bin/fps00200 pam
   @include common-auth
   ```

### Test it

`sudo -k` makes `sudo` forget that you already authenticated.

| Try | Expect |
|---|---|
| `sudo -k; sudo id -u` and touch with your finger | `0`, without a password |
| the same with another finger, 3 times | the password prompt |
| the same without touching | the password prompt after 10 seconds |
| the same with the reader unplugged | the password prompt right away |

If `sudo` is broken, restore the backup in the root terminal:

```bash
cp /root/pam-sudo.backup /etc/pam.d/sudo
```

### More fingers and users

`/etc/fps00200.users` has one fingerprint per line. A user can have several:

```
# user: fingerprint name
alice: right-index
alice: left-index
bob: bob-thumb
```

The names are those shown by `fps00200 list`. When you rename, delete or
re-enroll a fingerprint under another name, change this file too.

### sudo -i and the admin prompts of the desktop

`sudo -i` has its own file, `/etc/pam.d/sudo-i`. Add the same line there.

The admin prompts of the desktop use polkit. If `/etc/pam.d/polkit-1` does not
exist, copy the default first:

```bash
sudo cp -n /usr/lib/pam.d/polkit-1 /etc/pam.d/polkit-1
sudo sed -i '/^@include common-auth/i auth sufficient pam_exec.so quiet seteuid stdout /usr/local/bin/fps00200 pam' /etc/pam.d/polkit-1
```

Do not add the line to `common-auth`, which is
also used for logging in.

### When it does not work

The reason is in the system log:

```bash
sudo journalctl -t fps00200
```

| Message | Solution |
|---|---|
| `can be changed by others than root` | Install the program as in step 1. The users file and all directories above both files must also belong to root. |
| `no fingerprints for ... in /etc/fps00200.users` | Add a line for this user. |
| `the reader has no fingerprints of ...` | The name in the users file is not in `fps00200 list`. |
| `several fingerprints are named ...` | Rename or delete one of them by slot number. |
| `the user has no active local session` | You are not logged in at the screen, for example because you use SSH. Use your password. |
| `the request does not come from the active local session` | The same, or another user is at the screen. |
| `the reader is in use by another program` | Close that program, such as a waiting `fps00200 identify`. |
| `no reader found` | Plug in the reader. |
| `timed out waiting for a finger` | You have 10 seconds to touch it. |

If there is no message at all, the helper was not started: check the line in
`/etc/pam.d/sudo` and the path in it.

### Update or remove it

After an update of `fps00200`, repeat the `sudo install` command of step 1.

To remove it, delete the line from every file you added it to, and then the
program and the users file:

```bash
sudo sed -i '\#/usr/local/bin/fps00200 pam#d' /etc/pam.d/sudo
sudo rm /etc/fps00200.users /usr/local/bin/fps00200
```

### What it does not protect against

This is a convenience, not an extra lock.

- The reader does not sign its answers. Somebody with a fake reader and access
  to your unlocked computer can get root.
- Any program you run can call `sudo` and wait for your touch. Only touch the
  reader when you expect the question.
- With the udev rule installed, any program you run can rename or delete the
  fingerprints in the reader. If other people have a fingerprint in it, remove
  the rule and manage the reader with `sudo fps00200`.

Requests from SSH sessions always need the password, so nobody can wait
remotely for you to touch the reader. Any error also leads to the password
prompt.

## Using it together with fprintd

Only one program can use the reader at a time. The `mafpmoc` driver in recent
libfprint versions deletes all fingerprints in the reader whenever you enroll
a finger with it, including the ones made with `fps00200`.

## References

The protocol details come from the `mafpmoc` driver in
[libfprint](https://gitlab.freedesktop.org/libfprint/libfprint/-/merge_requests/492)
and the USB capture in its tests, and from
[libfprint-microarray](https://github.com/jdillon/libfprint-microarray). No code
was copied from them, and the packets in the tests were recorded from an
FPS00200.

## Disclaimer

This is not official Feintech or MicroarrayTechnology software. Use it at your
own risk: it comes without any warranty.

## License

MIT
