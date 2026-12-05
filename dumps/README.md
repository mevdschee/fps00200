# USB captures

Captures of the USB traffic between an FPS00200 (`3274:8012`) and the Windows
drivers of MicroarrayTechnology. They were made with USBPcap in a Windows
virtual machine. The folders are named after the driver version.

| File | Length | Contents |
|---|---|---|
| `9.47.11.214/handshake.pcapng` | 13 s | the driver starts the reader |
| `9.47.11.214/enroll.pcapng` | 60 s | enroll a finger, 8 samples |
| `9.47.11.214/match.pcapng` | 20 s | one failed match, then a successful one |
| `16.8.21.356/run.pcapng` | 55 s | start, enroll with 8 samples, two failed matches and a successful one |
| `18.5.54.172/run2.pcapng` | 57 s | start, enroll with 12 samples, two successful matches |

The version of the first three was not written down. It was derived from the
commands in them, which are those of the 9.47.11.214 driver.

The drivers are in the
[Microsoft Update Catalog](https://www.catalog.update.microsoft.com/Search.aspx?q=VID_3274%26PID_8012).

## Private data

The captures contain the serial number of the reader, which is also its chip
ID, and the SID of the Windows account that enrolled the finger. They contain
no fingerprint images or templates. Think twice before publishing them.

## Reading them

The reader is device 2 in all captures. Device 1 is the virtual pointer of the
virtual machine and causes most of the packets. This shows the commands and
answers of the reader:

```bash
tshark -r 18.5.54.172/run2.pcapng \
  -Y 'usb.device_address == 2 && usb.capdata' \
  -T fields -e frame.time_relative -e usb.endpoint_address -e usb.capdata
```

Commands go to endpoint `0x03`, answers come from `0x83`. Endpoint `0x82` sends
`04 e5` when a finger touches the sensor. The packet format is described in
[`mafp/packet.go`](../mafp/packet.go).

## Commands

Slots are two bytes, high byte first. An answer starts with a status, where
`00` is OK. Meanings marked with a question mark are guesses from the order of
the commands.

| Command | Meaning | 9.47 | 16.8 | 18.5 |
|---|---|---|---|---|
| `01` | capture an image, `02` means no finger | x | x | x |
| `02 nn` | extract the features of sample `nn` | x | x | x |
| `05` | combine the samples | x | x | x |
| `06 01 slot` | store the fingerprint | x | x | x |
| `0d` | delete all fingerprints | x | x | x |
| `1f 00` | bitmap of used slots | x | x | x |
| `23` | handshake, with a CRC-8 instead of the normal checksum | x | | |
| `33 00` | wait for a finger in low power mode? | x | x | x |
| `33 01` | prepare for detecting a finger? | x | x | x |
| `34` | chip ID and other data | | x | x |
| `35` | handshake, answers `MA` | | x | x |
| `56 04` | sensor type? Always `58` | x | x | x |
| `56 05` | unknown, always `01` | | x | x |
| `56 08` | report a failed match? | | x | |
| `56 09`, `56 0a` | start and end of a capture? | | x | x |
| `56 0b slot` | report a successful match? | | x | x |
| `66 slot` | compare with a slot, `01` means no match | x | x | x |
| `6e` | is the image usable | x | x | x |
| `6f` | was this part of the finger sampled before | x | x | x |
| `70` | model and version? | | x | x |
| `86 slot data` | write the 128 byte record of a slot | x | x | x |
| `87 slot` | read the record of a slot | x | x | x |

The drivers also send vendor control requests (type `c0`):

| Request | Meaning | 9.47 | 16.8 | 18.5 |
|---|---|---|---|---|
| `89` | finger interrupt on (1) or off (0) | x | x | x |
| `8a` | unknown, sent at the start | | x | x |
| `8b` | start (1) or end (0) of a capture? | x | | |
| `8c` | report a failed match? | x | | |
| `8d` | did a finger match during startup | x | | |

## Findings

- Windows deletes all fingerprints in the reader (`0d`) when it has none
  enrolled itself. The newer drivers did this at the start as well as when
  enrolling.
- Windows stores the SID of the user in the record where `fps00200` stores the
  name of the fingerprint.
- None of the captures show authentication of the reader. There is no
  challenge, key exchange or signature, and the answers to the two successful
  matches in `run2.pcapng` are identical. It is not known whether Windows would
  use a secure connection (SDCP) on a computer with Enhanced Sign-in Security.
