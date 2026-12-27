@echo off
rem "moraina <folder>" in a terminal: the installer puts this next to
rem moraina-cli.exe in <install folder>\bin, the folder it adds to the
rem PATH. It starts the Moraina beside bin (a running Moraina takes the
rem folder over), so the PATH holds no uninstall.exe and there is one
rem moraina.exe for the updater and the integration entries.
for %%I in ("%~dp0..") do start "" "%%~fI\moraina.exe" %*
