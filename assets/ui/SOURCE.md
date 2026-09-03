# UI icon sheet

`icon-buttons.png` is the source artwork supplied for the launcher UI.

`settings-button.png` is the bottom-right settings tile, prepared for runtime
use at 2× density (34 logical pixels, matching the PLAY/SETUP button height):

```sh
magick icon-buttons.png \
  -crop 350x350+847+852 +repage \
  -resize 68x68 -strip -define png:compression-level=9 \
  settings-button.png
```

The source sheet is retained for future icon extractions but is not embedded in
the launcher binary.

`scroll-icon.png` is derived from the MXL-team scroll tile (`scroll.png`,
the original 1254x1254 source is not embedded): center crop to the scroll
itself, Catmull-Rom downscale to 68x68 (@2x for the 34-logical-pixel
button), circular anti-aliased alpha applied by the one-shot tool in the
repository history (`mkicon`, stdlib image + x/image/draw).

Provenance: all files here derive from official Median XL launcher
artwork, used and redistributed with the written permission of the
Median XL team (see ../SOURCE.md).
