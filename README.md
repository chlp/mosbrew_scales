# Avto-Kontrol Scales

Reads the weight from the scale over a COM port and serves it over HTTP:
`GET http://localhost:8844/` returns the current weight as a plain number.
If no valid data has come from the scale for more than 30 seconds (or none has come
yet), it answers `503`, so a stale weight is never served as the current one.

On Windows it is a GUI app:

- the window shows the current weight, connection status and a log;
- the COM port is picked from the list of available ports ("Обновить" rescans),
  the baud rate and HTTP port are set there too; "Применить" saves `config.txt`
  and reconnects without restarting;
- the tray icon shows the weight in its tooltip; closing the window (X) hides it
  to the tray, the app exits only via the tray menu "Выход";
- only one instance runs: a second launch brings up the window of the running one.

Settings are kept in `config.txt` next to the exe (3 lines: COM port, baud rate, HTTP port).

On macOS/Linux it runs in console mode (for debugging).

## Compilation:

```
make build                    # build/go-mosbrew-scales-windows-{386,amd64}.exe
make release VERSION=v2.0.1   # build and publish a GitHub release with the exe files
```

Ready-made exe files are on the [Releases](https://github.com/chlp/mosbrew_scales/releases) page.

## Autostart on Windows

Put the exe into its own folder (`config.txt` is created next to it), start it and tick
"Запускать при входе в Windows". The app then starts at logon straight to the tray
(with the `-tray` flag); a normal second launch only shows the window.

The setting applies to the current user and stores the full path to the exe: after moving
the exe, tick the box again. If you used a shortcut in `shell:startup` before, delete it.

The Windows manifest (Common Controls v6, required by walk) and the icon are embedded
from `rsrc_windows_*.syso`. After changing `winres/` regenerate them:

```
make resources
```

Debugging via virtual COM port:
```
alexey-r-laptop:~ alexey$ socat -d -d pty,raw,echo=0 pty,raw,echo=0
2019/03/10 23:09:48 socat[30669] N PTY is /dev/ttys000
2019/03/10 23:09:48 socat[30669] N PTY is /dev/ttys003
2019/03/10 23:09:48 socat[30669] N starting data transfer loop with FDs [5,5] and [7,7]

printf '\x35\x12\x00\x00\r\n' > /dev/ttys003   # weight 1235: 3 BCD bytes (low first), status, CR LF

cat < /dev/ttys000 - to view the input
```

go run .

Example Data:
```
35 received len(6): 5   : 00110101 00000000 00000000 00000000 00001101 00001010  : ok!
40 received len(6): @  : 01000000 00000000 00000000 00100000 00001101 00001010  : not ok: strconv.Atoi: parsing "": invalid syntax
45 received len(6): E  : 01000101 00000000 00000000 00100000 00001101 00001010  : not ok: strconv.Atoi: parsing "": invalid syntax
50 received len(6): P   : 01010000 00000000 00000000 00000000 00001101 00001010  : not ok: strconv.Atoi: parsing "": invalid syntax
70 received len(6): u   : 01110101 00000000 00000000 00000000 00001101 00001010  : not ok: strconv.Atoi: parsing "": invalid syntax
80 received len(6): �  : 10000000 00000000 00000000 00100000 00001101 00001010  : not ok: strconv.Atoi: parsing "": invalid syntax
85 received len(6): �   : 10000101 00000000 00000000 00000000 00001101 00001010  : not ok: strconv.Atoi: parsing "": invalid syntax
95 received len(6): �   : 10010101 00000000 00000000 00000000 00001101 00001010  : not ok: strconv.Atoi: parsing "": invalid syntax
100 received len(6):    : 00000000 00000001 00000000 00000000 00001101 00001010  : not ok: strconv.Atoi: parsing "": invalid syntax
```
