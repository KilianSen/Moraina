Unicode true

####
## Please note: Template replacements don't work in this file. They are provided with default defines like
## mentioned underneath.
## If the keyword is not defined, "wails_tools.nsh" will populate them.
## If they are defined here, "wails_tools.nsh" will not touch them. This allows you to use this project.nsi manually
## from outside of Wails for debugging and development of the installer.
## 
## For development first make a wails nsis build to populate the "wails_tools.nsh":
## > wails build --target windows/amd64 --nsis
## Then you can call makensis on this file with specifying the path to your binary:
## For a AMD64 only installer:
## > makensis -DARG_WAILS_AMD64_BINARY=..\..\bin\app.exe
## For a ARM64 only installer:
## > makensis -DARG_WAILS_ARM64_BINARY=..\..\bin\app.exe
## For a installer with both architectures:
## > makensis -DARG_WAILS_AMD64_BINARY=..\..\bin\app-amd64.exe -DARG_WAILS_ARM64_BINARY=..\..\bin\app-arm64.exe
## Add -DARG_MORAINA_CLI_BINARY=..\..\bin\moraina-cli.exe to bundle the command-line tool
## (same architecture; build/windows/Taskfile.yml does). -DARG_MORAINA_LAUNCHER_BINARY=..\..\bin\moraina-launcher.exe
## (cmd/moraina-launcher, same architecture) is required: it becomes bin\moraina.exe and edits the PATH.
####
## The following information is taken from the wails_tools.nsh file, but they can be overwritten here.
####
## !define INFO_PROJECTNAME    "my-project" # Default "moraina"
## !define INFO_COMPANYNAME    "My Company" # Default "My Company"
## !define INFO_PRODUCTNAME    "My Product Name" # Default "My Product"
## !define INFO_PRODUCTVERSION "1.0.0"     # Default "0.1.0"
## !define INFO_COPYRIGHT      "(c) Now, My Company" # Default "© 2026, My Company"
###
## !define PRODUCT_EXECUTABLE  "Application.exe"      # Default "${INFO_PROJECTNAME}.exe"
## !define UNINST_KEY_NAME     "UninstKeyInRegistry"  # Default "${INFO_COMPANYNAME}${INFO_PRODUCTNAME}"
####
## !define REQUEST_EXECUTION_LEVEL "admin"            # Default "admin"  see also https://nsis.sourceforge.io/Docs/Chapter4.html
## !define WAILS_INSTALL_SCOPE     "user"             # Default "machine" - set to "user" for per-user install ($LOCALAPPDATA) without UAC prompt
####
## Include the wails tools
####
!include "wails_tools.nsh"

# The version information for this two must consist of 4 parts
VIProductVersion "${INFO_PRODUCTVERSION}.0"
VIFileVersion    "${INFO_PRODUCTVERSION}.0"

VIAddVersionKey "CompanyName"     "${INFO_COMPANYNAME}"
VIAddVersionKey "FileDescription" "${INFO_PRODUCTNAME} Installer"
VIAddVersionKey "ProductVersion"  "${INFO_PRODUCTVERSION}"
VIAddVersionKey "FileVersion"     "${INFO_PRODUCTVERSION}"
VIAddVersionKey "LegalCopyright"  "${INFO_COPYRIGHT}"
VIAddVersionKey "ProductName"     "${INFO_PRODUCTNAME}"

# Enable HiDPI support. https://nsis.sourceforge.io/Reference/ManifestDPIAware
ManifestDPIAware true

!include "MUI.nsh"
!include "LogicLib.nsh"
!include "Sections.nsh"
!include "WinMessages.nsh"

!define MUI_ICON "..\icon.ico"
!define MUI_UNICON "..\icon.ico"
# !define MUI_WELCOMEFINISHPAGE_BITMAP "resources\leftimage.bmp" #Include this to add a bitmap on the left side of the Welcome Page. Must be a size of 164x314
!define MUI_FINISHPAGE_NOAUTOCLOSE # Wait on the INSTFILES page so the user can take a look into the details of the installation steps
!define MUI_ABORTWARNING # This will warn the user if they exit from the installer.

!insertmacro MUI_PAGE_WELCOME # Welcome to the installer page.
# !insertmacro MUI_PAGE_LICENSE "resources\eula.txt" # Adds a EULA page to the installer
!define MUI_PAGE_CUSTOMFUNCTION_LEAVE dirLeave # Refuses a folder that holds other files (instDirOK).
!insertmacro MUI_PAGE_DIRECTORY # In which folder install page.
!define MUI_COMPONENTSPAGE_NODESC
!define MUI_COMPONENTSPAGE_TEXT_TOP "On the PATH, $\"moraina <folder>$\" opens Moraina on a folder and $\"moraina-cli$\" scans in the terminal."
!insertmacro MUI_PAGE_COMPONENTS # Add to PATH.
!insertmacro MUI_PAGE_INSTFILES # Installing page.
!insertmacro MUI_PAGE_FINISH # Finished installation page.

!insertmacro MUI_UNPAGE_INSTFILES # Uninstalling page

!insertmacro MUI_LANGUAGE "English" # Set the Language of the installer

## The following two statements can be used to sign the installer and the uninstaller. The path to the binaries are provided in %1
#!uninstfinalize 'signtool --file "%1"'
#!finalize 'signtool --file "%1"'

Name "${INFO_PRODUCTNAME}"
OutFile "..\..\..\bin\${INFO_PROJECTNAME}-${ARCH}-installer.exe" # Name of the installer's file.
!if "${WAILS_INSTALL_SCOPE}" == "user"
    InstallDir "$LOCALAPPDATA\Programs\${INFO_PRODUCTNAME}"
!else
    InstallDir "$PROGRAMFILES64\${INFO_COMPANYNAME}\${INFO_PRODUCTNAME}"
!endif
ShowInstDetails show # This will always show the installation details.

# The uninstall entry's root for the install scope (wails_tools.nsh writes it).
!if "${WAILS_INSTALL_SCOPE}" == "user"
    !define MORAINA_UNINST_ROOT HKCU
!else
    !define MORAINA_UNINST_ROOT HKLM
!endif

# The .moraina file type: a double-click opens a saved scan in Moraina
# (a running Moraina shows it: the single instance hand-over). Written
# here rather than through config.yml's fileAssociations, whose generated
# wails.associateFiles would not check, on uninstall, that the entries
# are still Moraina's. Below Software\Classes of the install scope's root
# (SHCTX: HKLM for all users, HKCU for a per-user install).
!define MORAINA_EXT ".moraina"
!define MORAINA_PROGID "Moraina.Scan"
!define MORAINA_MIME "application/x-moraina-scan"

!macro moraina.notifyAssoc
    # SHChangeNotify(SHCNE_ASSOCCHANGED, SHCNF_IDLIST): Explorer reloads
    # the icons and verbs of the file types.
    System::Call 'shell32::SHChangeNotify(i 0x08000000, i 0, p 0, p 0)'
!macroend

!macro moraina.associate
    WriteRegStr SHCTX "Software\Classes\${MORAINA_PROGID}" "" "Moraina scan"
    WriteRegStr SHCTX "Software\Classes\${MORAINA_PROGID}" "FriendlyTypeName" "Moraina scan"
    WriteRegStr SHCTX "Software\Classes\${MORAINA_PROGID}\DefaultIcon" "" '"$INSTDIR\${PRODUCT_EXECUTABLE}",0'
    WriteRegStr SHCTX "Software\Classes\${MORAINA_PROGID}\shell" "" "open"
    WriteRegStr SHCTX "Software\Classes\${MORAINA_PROGID}\shell\open\command" "" '"$INSTDIR\${PRODUCT_EXECUTABLE}" "%1"'
    # The extension: Moraina's unless another program already has it
    # (then Moraina is offered under "Open with").
    ReadRegStr $0 SHCTX "Software\Classes\${MORAINA_EXT}" ""
    ${If} $0 == ""
    ${OrIf} $0 == "${MORAINA_PROGID}"
        WriteRegStr SHCTX "Software\Classes\${MORAINA_EXT}" "" "${MORAINA_PROGID}"
    ${EndIf}
    ReadRegStr $0 SHCTX "Software\Classes\${MORAINA_EXT}" "Content Type"
    ${If} $0 == ""
        WriteRegStr SHCTX "Software\Classes\${MORAINA_EXT}" "Content Type" "${MORAINA_MIME}"
    ${EndIf}
    WriteRegStr SHCTX "Software\Classes\${MORAINA_EXT}\OpenWithProgids" "${MORAINA_PROGID}" ""
    !insertmacro moraina.notifyAssoc
!macroend

# 1 if no Moraina was installed before (no uninstall entry): only a first
# install puts a shortcut on the desktop when run silently, so that an
# automatic update (the updater runs the installer with /S) does not bring
# back a shortcut the user deleted.
Var firstInstall

# The PATH: $INSTDIR\bin is added to the user's PATH (an install for one
# user) or the system's (for all users). It holds only moraina-cli.exe and
# moraina.exe, the launcher (cmd/moraina-launcher), which starts
# $INSTDIR\moraina.exe: on the PATH, the install folder itself would make
# "uninstall" run Moraina's uninstaller. Installers before bin\ added
# $INSTDIR; applyPath moves that entry, and the entries of an earlier
# install into another folder. The launcher edits the PATH (moraina.path):
# NSIS strings would cut a long one at 1024 characters, and a PowerShell
# script can be blocked by Group Policy or Constrained Language Mode.
!ifndef ARG_MORAINA_LAUNCHER_BINARY
    !error "Pass -DARG_MORAINA_LAUNCHER_BINARY=<moraina-launcher.exe> (build/windows/Taskfile.yml: build:launcher)."
!endif
!if "${WAILS_INSTALL_SCOPE}" == "user"
    !define MORAINA_PATH_SCOPE user
!else
    !define MORAINA_PATH_SCOPE machine
!endif

# pathChoice is what the last install chose (the uninstall entry's
# AddToPath): "1" added, "0" not, "" no choice yet (a first install, or one
# from before the option).
Var pathChoice

# pathDir is the folder moraina.path adds or removes.
Var pathDir

# oldDir is the folder the uninstall entry named before this install
# (registeredDir in .onInit), "" if none.
Var oldDir

# The components page's only choice, ticked unless the last install was
# told not to; a silent install ignores it. Its work is done at the end of
# the install (applyPath), which also takes the entry out when it is
# unticked.
Section "Add Moraina to PATH" SecPath
SectionEnd

# moraina.path runs the launcher in $INSTDIR\bin to ACTION (add, remove)
# $pathDir and leaves its exit code in $0: 0 changed, 2 nothing to do,
# else failed (1, or the launcher could not run). The launcher tells
# Explorer about a change (WM_SETTINGCHANGE). --dir comes last: a folder
# ending in a backslash would make its closing quote a literal one, which
# the launcher drops.
!macro moraina.path ACTION
    StrCpy $0 1
    ${If} ${FileExists} "$INSTDIR\bin\${PRODUCT_EXECUTABLE}"
        ClearErrors
        ExecWait '"$INSTDIR\bin\${PRODUCT_EXECUTABLE}" --moraina-path ${ACTION} --scope ${MORAINA_PATH_SCOPE} --dir "$pathDir"' $0
        ${If} ${Errors}
            StrCpy $0 1
        ${EndIf}
    ${EndIf}
!macroend

# removeOldPath takes out the entries an earlier install chose: that of
# an installer before bin\ ($INSTDIR) and those of an install into another
# folder ($oldDir\bin, $oldDir). It sets $1 to 0 if it removed one, 2 if
# there was none.
Function removeOldPath
    StrCpy $1 2
    StrCpy $pathDir "$INSTDIR"
    !insertmacro moraina.path remove
    ${If} $0 == 0
        StrCpy $1 0
        DetailPrint "Removed $pathDir (an earlier install) from the PATH."
    ${EndIf}
    ${If} $oldDir != ""
    ${AndIf} $oldDir != $INSTDIR # NSIS compares ignoring case
        StrCpy $pathDir "$oldDir\bin"
        !insertmacro moraina.path remove
        ${If} $0 == 0
            StrCpy $1 0
            DetailPrint "Removed $pathDir (an earlier install) from the PATH."
        ${EndIf}
        StrCpy $pathDir "$oldDir"
        !insertmacro moraina.path remove
        ${If} $0 == 0
            StrCpy $1 0
            DetailPrint "Removed $pathDir (an earlier install) from the PATH."
        ${EndIf}
    ${EndIf}
    StrCpy $pathDir "$INSTDIR\bin"
FunctionEnd

# applyPath adds $INSTDIR\bin to the PATH or takes it out, as the
# components page says, and keeps the choice for the next install.
# Entries of an earlier install (removeOldPath) move to $INSTDIR\bin: they
# go only once it is on the PATH, so that a failed add leaves "moraina"
# working from the old entry rather than from none.
#
# A silent install (/S: the updater, or a scripted install) never adds the
# entry, as nobody saw the box: not on an update of an install from
# before the option (no AddToPath yet), not after the user took the entry
# out, and not on a first install either (AddToPath stays unset, so the
# next interactive install offers the box ticked). The one exception is
# moving an entry the user chose: that of an installer before bin\, or
# that of an earlier install into another folder, whose copy of Moraina
# would otherwise still start for "moraina" (it comes first on the PATH).
# Whether there is one is only known by removing it (the launcher edits
# the PATH, which NSIS strings may be too short for), so the entry is
# added first and taken out again if nothing moved to it.
Function applyPath
    SetRegView 64
    StrCpy $pathDir "$INSTDIR\bin"
    ${If} ${Silent}
        ${If} $pathChoice != 1
            Return
        ${EndIf}
        !insertmacro moraina.path add
        StrCpy $2 $0 # 0 added, 2 on the PATH already
        ${If} $2 != 0
        ${AndIf} $2 != 2
            DetailPrint "Could not add $pathDir to the PATH ($2): earlier entries are kept."
            Return
        ${EndIf}
        Call removeOldPath
        ${If} $1 == 0
            DetailPrint "Moved the PATH entry to $pathDir."
        ${ElseIf} $2 == 0
            # Nothing moved: the user had taken the entry out.
            !insertmacro moraina.path remove
        ${EndIf}
        Return
    ${EndIf}
    ${If} ${SectionIsSelected} ${SecPath}
        !insertmacro moraina.path add
        ${If} $0 == 0
            DetailPrint "Added $pathDir to the PATH."
        ${ElseIf} $0 == 2
            DetailPrint "$pathDir is on the PATH already."
        ${Else}
            DetailPrint "Could not add $pathDir to the PATH ($0): earlier entries are kept."
            Return
        ${EndIf}
        ${If} $pathChoice == 1
            Call removeOldPath
        ${EndIf}
        WriteRegStr ${MORAINA_UNINST_ROOT} "${UNINST_KEY}" "AddToPath" "1"
    ${Else}
        ${If} $pathChoice == 1
            Call removeOldPath
            !insertmacro moraina.path remove
            ${If} $0 == 0
                DetailPrint "Removed $pathDir from the PATH."
            ${EndIf}
        ${EndIf}
        WriteRegStr ${MORAINA_UNINST_ROOT} "${UNINST_KEY}" "AddToPath" "0"
    ${EndIf}
FunctionEnd

# registeredDir sets $1 to the folder the uninstall entry names (its
# InstallLocation, or the folder of its UninstallString, which installers
# before InstallLocation wrote), "" if there is none.
Function registeredDir
    SetRegView 64
    ReadRegStr $1 ${MORAINA_UNINST_ROOT} "${UNINST_KEY}" "InstallLocation"
    ${If} $1 == ""
        ReadRegStr $1 ${MORAINA_UNINST_ROOT} "${UNINST_KEY}" "UninstallString"
        ${If} $1 != ""
            StrCpy $2 $1 1
            ${If} $2 == '"'
                StrCpy $1 $1 "" 1
                StrCpy $1 $1 -1
            ${EndIf}
            ${GetParent} $1 $1
        ${EndIf}
    ${EndIf}
FunctionEnd

# instDirOK sets $0 to 1 if Moraina may install into $INSTDIR: a folder
# that does not exist yet or is empty, or one Moraina is installed in (its
# uninstall entry names it, or it holds Moraina and its uninstaller). The
# uninstaller only removes the files the installer put there, but a folder
# holding other files would still be left with Moraina's mixed into it.
Function instDirOK
    Push $1
    Push $2
    StrCpy $0 1
    Call registeredDir
    ${If} $1 != ""
    ${AndIf} $1 == $INSTDIR
        Goto done
    ${EndIf}
    ${If} ${FileExists} "$INSTDIR\${PRODUCT_EXECUTABLE}"
    ${AndIf} ${FileExists} "$INSTDIR\uninstall.exe"
        Goto done
    ${EndIf}
    ClearErrors
    FindFirst $1 $2 "$INSTDIR\*"
    ${DoWhile} $2 != ""
        ${If} $2 != "."
        ${AndIf} $2 != ".."
            StrCpy $0 0
            ${Break}
        ${EndIf}
        FindNext $1 $2
    ${Loop}
    FindClose $1
    done:
    Pop $2
    Pop $1
FunctionEnd

Function dirLeave
    Call instDirOK
    ${If} $0 != 1
        MessageBox MB_OK|MB_ICONEXCLAMATION "$INSTDIR already holds other files.$\r$\n$\r$\nChoose an empty or a new folder for ${INFO_PRODUCTNAME}, for example $INSTDIR\${INFO_PRODUCTNAME}."
        Abort
    ${EndIf}
FunctionEnd

Function .onInit
   !insertmacro wails.checkArchitecture

   Call registeredDir
   StrCpy $oldDir $1
   ${If} $1 == ""
       StrCpy $firstInstall 1
   ${Else}
       StrCpy $firstInstall 0
   ${EndIf}

   SetRegView 64
   ReadRegStr $pathChoice ${MORAINA_UNINST_ROOT} "${UNINST_KEY}" "AddToPath"
   ${If} $pathChoice == 0
       !insertmacro UnselectSection ${SecPath}
   ${EndIf}

   # A silent install (/S /D=...) skips the directory page: check the
   # folder here. Error level 2 is NSIS's "aborted by script".
   ${If} ${Silent}
       Call instDirOK
       ${If} $0 != 1
           SetErrorLevel 2
           Abort
       ${EndIf}
   ${EndIf}
FunctionEnd

Section
    !insertmacro wails.setShellContext

    !insertmacro wails.webview2runtime

    SetOutPath $INSTDIR
    
    !insertmacro wails.files
    # bin: the folder for the PATH (applyPath). Installers before it put
    # moraina-cli.exe next to Moraina.
    Delete "$INSTDIR\moraina-cli.exe"
    SetOutPath "$INSTDIR\bin"
    !ifdef ARG_MORAINA_CLI_BINARY
        File "/oname=moraina-cli.exe" "${ARG_MORAINA_CLI_BINARY}"
    !endif
    # The launcher (cmd/moraina-launcher); installers before it put
    # moraina.cmd here.
    File "/oname=${PRODUCT_EXECUTABLE}" "${ARG_MORAINA_LAUNCHER_BINARY}"
    Delete "$INSTDIR\bin\moraina.cmd"
    SetOutPath $INSTDIR
    # The license and the third-party notices (go run ./tools/notices).
    File "/oname=LICENSE.txt" "..\..\..\LICENSE"
    File "..\..\..\THIRD-PARTY-NOTICES.md"

    CreateShortcut "$SMPROGRAMS\${INFO_PRODUCTNAME}.lnk" "$INSTDIR\${PRODUCT_EXECUTABLE}"
    ${If} $firstInstall == 1
    ${OrIfNot} ${Silent}
        CreateShortCut "$DESKTOP\${INFO_PRODUCTNAME}.lnk" "$INSTDIR\${PRODUCT_EXECUTABLE}"
    ${EndIf}

    # Not wails.associateFiles (config.yml lists .moraina for the MSIX):
    # moraina.associate below.
    !insertmacro wails.associateCustomProtocols
    
    !insertmacro wails.writeUninstaller

    # Moraina's updater takes a folder for an installed Moraina only if the
    # uninstall entry names it (internal/update/install_windows.go).
    SetRegView 64
    !insertmacro moraina.associate
    WriteRegStr ${MORAINA_UNINST_ROOT} "${UNINST_KEY}" "InstallLocation" "$INSTDIR"

    Call applyPath
SectionEnd

# un.ourCommand sets $R1 to 1 if the command line $R0 starts Moraina from
# this install folder: what Moraina itself writes for autostart and the
# context menu (internal/integrate/windows.go). Another copy's entries
# (a portable Moraina) are left alone.
Function un.ourCommand
    Push $R4
    Push $R5
    StrCpy $R1 0
    StrCpy $R4 '"$INSTDIR\${PRODUCT_EXECUTABLE}"'
    StrLen $R5 $R4
    StrCpy $R5 $R0 $R5
    ${If} $R0 != ""
    ${AndIf} $R5 == $R4
        StrCpy $R1 1
    ${EndIf}
    Pop $R5
    Pop $R4
FunctionEnd

!macro moraina.removeVerb ROOT KEY
    ReadRegStr $R0 ${ROOT} "${KEY}\command" ""
    Call un.ourCommand
    ${If} $R1 == 1
        DeleteRegKey ${ROOT} "${KEY}"
    ${EndIf}
!macroend

# Removes the .moraina file type, if its command still starts this
# install's Moraina: only the entries the installer wrote, and the
# extension's key only if nothing else is left in it.
!macro moraina.unassociate
    ReadRegStr $R0 SHCTX "Software\Classes\${MORAINA_PROGID}\shell\open\command" ""
    Call un.ourCommand
    ${If} $R1 == 1
        DeleteRegKey SHCTX "Software\Classes\${MORAINA_PROGID}"
        DeleteRegValue SHCTX "Software\Classes\${MORAINA_EXT}\OpenWithProgids" "${MORAINA_PROGID}"
        ReadRegStr $R0 SHCTX "Software\Classes\${MORAINA_EXT}" ""
        ${If} $R0 == "${MORAINA_PROGID}"
            DeleteRegValue SHCTX "Software\Classes\${MORAINA_EXT}" ""
        ${EndIf}
        ReadRegStr $R0 SHCTX "Software\Classes\${MORAINA_EXT}" "Content Type"
        ${If} $R0 == "${MORAINA_MIME}"
            DeleteRegValue SHCTX "Software\Classes\${MORAINA_EXT}" "Content Type"
        ${EndIf}
        StrCpy $R0 "Software\Classes\${MORAINA_EXT}\OpenWithProgids"
        Call un.deleteKeyIfEmpty
        StrCpy $R0 "Software\Classes\${MORAINA_EXT}"
        Call un.deleteKeyIfEmpty
        !insertmacro moraina.notifyAssoc
    ${EndIf}
!macroend

# un.deleteKeyIfEmpty deletes the key $R0 below SHCTX if it has neither
# subkeys nor values (DeleteRegKey /ifempty ignores values before NSIS
# 3.07).
Function un.deleteKeyIfEmpty
    Push $R4
    ClearErrors
    EnumRegKey $R4 SHCTX $R0 0
    ${IfNot} ${Errors}
    ${AndIf} $R4 == ""
        ClearErrors
        EnumRegValue $R4 SHCTX $R0 0
        ${IfNot} ${Errors}
        ${AndIf} $R4 == ""
            DeleteRegKey SHCTX $R0
        ${EndIf}
    ${EndIf}
    Pop $R4
FunctionEnd

# Removes the autostart entry and the Explorer context menu verbs that
# Moraina writes below <ROOT>\<PREFIX>Software when the user turns them on.
!macro moraina.removeIntegration ROOT PREFIX
    ReadRegStr $R0 ${ROOT} "${PREFIX}Software\Microsoft\Windows\CurrentVersion\Run" "${INFO_PRODUCTNAME}"
    Call un.ourCommand
    ${If} $R1 == 1
        DeleteRegValue ${ROOT} "${PREFIX}Software\Microsoft\Windows\CurrentVersion\Run" "${INFO_PRODUCTNAME}"
    ${EndIf}
    !insertmacro moraina.removeVerb ${ROOT} "${PREFIX}Software\Classes\Directory\shell\Moraina"
    !insertmacro moraina.removeVerb ${ROOT} "${PREFIX}Software\Classes\Drive\shell\Moraina"
    !insertmacro moraina.removeVerb ${ROOT} "${PREFIX}Software\Classes\Directory\Background\shell\Moraina"
!macroend

# un.isLink sets $R1 to 1 if the path $R0 is a link (a reparse point:
# symbolic link, junction), else 0, also when it does not exist.
Function un.isLink
    System::Call 'kernel32::GetFileAttributesW(w R0) i .R1'
    ${If} $R1 = -1
        StrCpy $R1 0
    ${Else}
        IntOp $R1 $R1 & 0x400 # FILE_ATTRIBUTE_REPARSE_POINT
        ${If} $R1 <> 0
            StrCpy $R1 1
        ${EndIf}
    ${EndIf}
FunctionEnd

# Removes the folder PARENT\NAME in the user's profile with all it holds,
# unless PARENT or the folder is a link: an uninstall for all users runs
# elevated, and must not delete where a link the user's programs could
# have made points to.
!macro moraina.removeUserDir PARENT NAME
    StrCpy $R0 "${PARENT}"
    Call un.isLink
    ${If} $R1 == 0
        StrCpy $R0 "${PARENT}\${NAME}"
        Call un.isLink
        ${If} $R1 == 0
            RMDir /r "${PARENT}\${NAME}"
        ${EndIf}
    ${EndIf}
!macroend

Section "uninstall" 
    !insertmacro wails.setShellContext

    # The PATH entry, if there is one (applyPath; installers before bin\
    # added $INSTDIR itself), while the launcher that removes it is there.
    StrCpy $pathDir "$INSTDIR\bin"
    !insertmacro moraina.path remove
    ${If} $0 != 0
    ${AndIf} $0 != 2
        DetailPrint "Could not remove $pathDir from the PATH ($0)."
    ${EndIf}
    StrCpy $pathDir "$INSTDIR"
    !insertmacro moraina.path remove

    # Only what the installer put there: the folder may hold other files
    # (it is removed below only if it is empty then).
    Delete "$INSTDIR\${PRODUCT_EXECUTABLE}"
    Delete "$INSTDIR\moraina-cli.exe"
    Delete "$INSTDIR\bin\moraina-cli.exe"
    Delete "$INSTDIR\bin\${PRODUCT_EXECUTABLE}"
    Delete "$INSTDIR\bin\moraina.cmd"
    RMDir "$INSTDIR\bin"
    Delete "$INSTDIR\LICENSE.txt"
    Delete "$INSTDIR\THIRD-PARTY-NOTICES.md"

    Delete "$SMPROGRAMS\${INFO_PRODUCTNAME}.lnk"
    Delete "$DESKTOP\${INFO_PRODUCTNAME}.lnk"

    !insertmacro wails.unassociateCustomProtocols

    # Moraina's own integration lives in the registry of the user who
    # turned it on. The user running the uninstaller, and for an install
    # for all users (elevated) every user whose registry is loaded, which
    # includes the one who started an elevated uninstall as someone else.
    SetRegView 64
    !insertmacro moraina.unassociate
    !insertmacro moraina.removeIntegration HKCU ""
    !if "${WAILS_INSTALL_SCOPE}" != "user"
        StrCpy $R2 0
        ${Do}
            ClearErrors
            EnumRegKey $R3 HKU "" $R2
            ${If} ${Errors}
            ${OrIf} $R3 == ""
                ${Break}
            ${EndIf}
            IntOp $R2 $R2 + 1
            !insertmacro moraina.removeIntegration HKU "$R3\"
        ${Loop}
    !endif

    # Per-user data is in the profile of the user running the uninstaller,
    # also for an install for all users: the WebView2 data folder
    # (%APPDATA%\moraina.exe, and the elevated instance's in
    # %LOCALAPPDATA%\Moraina) and downloaded updates (%LOCALAPPDATA%;
    # earlier versions kept them in %APPDATA%). The settings stay.
    SetShellVarContext current
    !insertmacro moraina.removeUserDir "$APPDATA" "${PRODUCT_EXECUTABLE}"
    !insertmacro moraina.removeUserDir "$LOCALAPPDATA\${INFO_PRODUCTNAME}" "WebView2-Elevated"
    !insertmacro moraina.removeUserDir "$LOCALAPPDATA\${INFO_PRODUCTNAME}" "updates"
    RMDir "$LOCALAPPDATA\${INFO_PRODUCTNAME}"
    !insertmacro moraina.removeUserDir "$APPDATA\${INFO_PRODUCTNAME}" "updates"
    !insertmacro wails.setShellContext

    !insertmacro wails.deleteUninstaller

    RMDir "$INSTDIR"
SectionEnd
