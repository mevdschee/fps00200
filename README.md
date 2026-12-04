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
