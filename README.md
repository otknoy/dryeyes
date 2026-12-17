# ⚡ Flash

**Fast Image Viewer** 💨

A fast Go image viewer for flipping through a folder of images.

## 🚀 Getting started

Building requires Go 1.27.5 or later. Running Flash on Linux requires X11 or XWayland and a compatible graphics driver.

```sh
go install github.com/otknoy/flash@latest
flash ~/Pictures
```

`go install` puts the executable in `$GOBIN` if set, or `$(go env GOPATH)/bin` otherwise. Add that directory to your `PATH` to run `flash` by name.

To build from a checkout:

```sh
go build -o flash .
./flash ~/Pictures
```

Without arguments, Flash opens your home directory. Pass an image or folder path on the command line, or drag it onto the window. Flash supports **JPEG, PNG, and static WebP** and respects JPEG EXIF orientation.

Files and folders whose names start with a dot are hidden by default. Opening a hidden image directly enables their display.

## ⌨️ Controls

| Key | Action |
| --- | --- |
| `j` / `k` | Next / previous image. Hold to keep going. ⏩ |
| `Tab` | Toggle the built-in file browser |
| `a` | Show / hide dotfiles and dotfolders |
| `j` / `k` | Move down / up in the file browser |
| `h` / `l` | Go to the parent folder / enter the selected folder |
| `Enter` | Open the selected image or folder |
| `0` / `1` | Fit to window / actual size |
| `=` / `-` | Zoom in / out |
| `F` / `Q` | Toggle fullscreen / quit |

The status bar shows CPU usage and resident memory (RSS). In fullscreen, the status bar is hidden, and the cursor disappears after two seconds without mouse movement.

## 🏎️ Preloading

Flash preloads up to 256 images in each direction, depending on image size and available memory. It also prepares nearby images for the GPU ahead of time. Large JPEGs are downscaled during decoding, and Flash loads the full-resolution image when needed for actual-size viewing or zooming.
