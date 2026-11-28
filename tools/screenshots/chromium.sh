#!/bin/sh
# Partial raster can round the antialiasing of iframe corners differently
# across captures of the same page.
exec /usr/bin/chromium --disable-partial-raster "$@"
