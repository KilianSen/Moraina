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
####
## The following information is taken from the wails_tools.nsh file, but they can be overwritten here.
####
## !define INFO_PROJECTNAME    "my-project" # Default "diskvis"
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

!define MUI_ICON "..\icon.ico"
!define MUI_UNICON "..\icon.ico"
# !define MUI_WELCOMEFINISHPAGE_BITMAP "resources\leftimage.bmp" #Include this to add a bitmap on the left side of the Welcome Page. Must be a size of 164x314
!define MUI_FINISHPAGE_NOAUTOCLOSE # Wait on the INSTFILES page so the user can take a look into the details of the installation steps
!define MUI_ABORTWARNING # This will warn the user if they exit from the installer.

!insertmacro MUI_PAGE_WELCOME # Welcome to the installer page.
# !insertmacro MUI_PAGE_LICENSE "resources\eula.txt" # Adds a EULA page to the installer
!define MUI_PAGE_CUSTOMFUNCTION_LEAVE dirLeave # Refuses a folder that holds other files (instDirOK).
!insertmacro MUI_PAGE_DIRECTORY # In which folder install page.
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
    !define DISKVIS_UNINST_ROOT HKCU
!else
    !define DISKVIS_UNINST_ROOT HKLM
!endif

# 1 if no DiskVis was installed before (no uninstall entry): only a first
# install puts a shortcut on the desktop when run silently, so that an
# automatic update (the updater runs the installer with /S) does not bring
# back a shortcut the user deleted.
Var firstInstall

# registeredDir sets $1 to the folder the uninstall entry names (its
# InstallLocation, or the folder of its UninstallString, which installers
# before InstallLocation wrote), "" if there is none.
Function registeredDir
    SetRegView 64
    ReadRegStr $1 ${DISKVIS_UNINST_ROOT} "${UNINST_KEY}" "InstallLocation"
    ${If} $1 == ""
        ReadRegStr $1 ${DISKVIS_UNINST_ROOT} "${UNINST_KEY}" "UninstallString"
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

# instDirOK sets $0 to 1 if DiskVis may install into $INSTDIR: a folder
# that does not exist yet or is empty, or one DiskVis is installed in (its
# uninstall entry names it, or it holds DiskVis and its uninstaller). The
# uninstaller only removes the files the installer put there, but a folder
# holding other files would still be left with DiskVis's mixed into it.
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
   ${If} $1 == ""
       StrCpy $firstInstall 1
   ${Else}
       StrCpy $firstInstall 0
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

    CreateShortcut "$SMPROGRAMS\${INFO_PRODUCTNAME}.lnk" "$INSTDIR\${PRODUCT_EXECUTABLE}"
    ${If} $firstInstall == 1
    ${OrIfNot} ${Silent}
        CreateShortCut "$DESKTOP\${INFO_PRODUCTNAME}.lnk" "$INSTDIR\${PRODUCT_EXECUTABLE}"
    ${EndIf}

    !insertmacro wails.associateFiles
    !insertmacro wails.associateCustomProtocols
    
    !insertmacro wails.writeUninstaller

    # DiskVis's updater takes a folder for an installed DiskVis only if the
    # uninstall entry names it (internal/update/install_windows.go).
    SetRegView 64
    WriteRegStr ${DISKVIS_UNINST_ROOT} "${UNINST_KEY}" "InstallLocation" "$INSTDIR"
SectionEnd

# un.ourCommand sets $R1 to 1 if the command line $R0 starts DiskVis from
# this install folder: what DiskVis itself writes for autostart and the
# context menu (internal/integrate/windows.go). Another copy's entries
# (a portable DiskVis) are left alone.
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

!macro diskvis.removeVerb ROOT KEY
    ReadRegStr $R0 ${ROOT} "${KEY}\command" ""
    Call un.ourCommand
    ${If} $R1 == 1
        DeleteRegKey ${ROOT} "${KEY}"
    ${EndIf}
!macroend

# Removes the autostart entry and the Explorer context menu verbs that
# DiskVis writes below <ROOT>\<PREFIX>Software when the user turns them on.
!macro diskvis.removeIntegration ROOT PREFIX
    ReadRegStr $R0 ${ROOT} "${PREFIX}Software\Microsoft\Windows\CurrentVersion\Run" "${INFO_PRODUCTNAME}"
    Call un.ourCommand
    ${If} $R1 == 1
        DeleteRegValue ${ROOT} "${PREFIX}Software\Microsoft\Windows\CurrentVersion\Run" "${INFO_PRODUCTNAME}"
    ${EndIf}
    !insertmacro diskvis.removeVerb ${ROOT} "${PREFIX}Software\Classes\Directory\shell\DiskVis"
    !insertmacro diskvis.removeVerb ${ROOT} "${PREFIX}Software\Classes\Drive\shell\DiskVis"
    !insertmacro diskvis.removeVerb ${ROOT} "${PREFIX}Software\Classes\Directory\Background\shell\DiskVis"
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
!macro diskvis.removeUserDir PARENT NAME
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

    # Only what the installer put there: the folder may hold other files
    # (it is removed below only if it is empty then).
    Delete "$INSTDIR\${PRODUCT_EXECUTABLE}"

    Delete "$SMPROGRAMS\${INFO_PRODUCTNAME}.lnk"
    Delete "$DESKTOP\${INFO_PRODUCTNAME}.lnk"

    !insertmacro wails.unassociateFiles
    !insertmacro wails.unassociateCustomProtocols

    # DiskVis's own integration lives in the registry of the user who
    # turned it on. The user running the uninstaller, and for an install
    # for all users (elevated) every user whose registry is loaded, which
    # includes the one who started an elevated uninstall as someone else.
    SetRegView 64
    !insertmacro diskvis.removeIntegration HKCU ""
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
            !insertmacro diskvis.removeIntegration HKU "$R3\"
        ${Loop}
    !endif

    # Per-user data is in the profile of the user running the uninstaller,
    # also for an install for all users: the WebView2 data folder
    # (%APPDATA%\diskvis.exe, and the elevated instance's in
    # %LOCALAPPDATA%\DiskVis) and downloaded updates (%LOCALAPPDATA%;
    # earlier versions kept them in %APPDATA%). The settings stay.
    SetShellVarContext current
    !insertmacro diskvis.removeUserDir "$APPDATA" "${PRODUCT_EXECUTABLE}"
    !insertmacro diskvis.removeUserDir "$LOCALAPPDATA\${INFO_PRODUCTNAME}" "WebView2-Elevated"
    !insertmacro diskvis.removeUserDir "$LOCALAPPDATA\${INFO_PRODUCTNAME}" "updates"
    RMDir "$LOCALAPPDATA\${INFO_PRODUCTNAME}"
    !insertmacro diskvis.removeUserDir "$APPDATA\${INFO_PRODUCTNAME}" "updates"
    !insertmacro wails.setShellContext

    !insertmacro wails.deleteUninstaller

    RMDir "$INSTDIR"
SectionEnd
