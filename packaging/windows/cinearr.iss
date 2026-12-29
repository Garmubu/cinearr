; Windows installer of Cinearr (Inno Setup 6.3 or newer).
;
; Built by the release workflow:
;   iscc /DAppVersion=0.2.0 /DNumericVersion=0.2.0.0 /DSourceDir=<folder with
;        cinearr.exe, update.exe, uninstall.exe, LICENSE,
;        THIRD-PARTY-LICENSES.txt and player\, the Cinearr player made by
;        packaging/player/fetch.sh>
;        /DRepoURL=https://github.com/<owner>/<repo>
;        /O<output folder> packaging\windows\cinearr.iss
;
; A beta (AppVersion=0.9.0_1, NumericVersion=0.9.0.1) has the same AppId:
; it replaces the stable installation and the other way round.
;
; - installs for the current user (no administrator rights), in the folder
;   of the user's choice, with a Start Menu shortcut and an optional desktop
;   shortcut;
; - refuses to run over an existing installation and offers update.exe or
;   uninstall.exe instead; update.exe runs it with /UPDATE to update;
; - uninstalling asks whether the data of Cinearr is deleted too, with the
;   buttons "Delete the data" and "Keep the data" (uninstall.exe asks first,
;   with a check box, and passes /DELETEDATA=yes|no).

#ifndef AppVersion
  #define AppVersion "0.0.0"
#endif
; version information of setup.exe: numbers only (X.Y.Z.N)
#ifndef NumericVersion
  #define NumericVersion AppVersion
#endif
#ifndef SourceDir
  #define SourceDir "..\..\dist\windows-amd64"
#endif
#ifndef RepoURL
  #define RepoURL "https://github.com"
#endif

[Setup]
AppId={{8F0C1C2A-6B1E-4C1B-9E55-0C1F2A9D7E31}
AppName=Cinearr
AppVersion={#AppVersion}
AppVerName=Cinearr {#AppVersion}
AppPublisher=Cinearr contributors
AppPublisherURL={#RepoURL}
AppSupportURL={#RepoURL}/issues
AppUpdatesURL={#RepoURL}/releases
VersionInfoVersion={#NumericVersion}
DefaultDirName={autopf}\Cinearr
DisableDirPage=no
DisableProgramGroupPage=yes
PrivilegesRequired=lowest
ArchitecturesAllowed=x64compatible
ArchitecturesInstallIn64BitMode=x64compatible
MinVersion=10.0
SetupIconFile=..\icons\cinearr.ico
UninstallDisplayIcon={app}\cinearr.exe
UninstallDisplayName=Cinearr
WizardStyle=modern
Compression=lzma2/max
SolidCompression=yes
CloseApplications=yes
RestartApplications=no
ShowLanguageDialog=auto
OutputBaseFilename=Cinearr-Setup-{#AppVersion}

[Languages]
Name: "en"; MessagesFile: "compiler:Default.isl"
Name: "fr"; MessagesFile: "compiler:Languages\French.isl"
Name: "es"; MessagesFile: "compiler:Languages\Spanish.isl"
Name: "it"; MessagesFile: "compiler:Languages\Italian.isl"
Name: "de"; MessagesFile: "compiler:Languages\German.isl"
Name: "pt"; MessagesFile: "compiler:Languages\Portuguese.isl"
Name: "ptbr"; MessagesFile: "compiler:Languages\BrazilianPortuguese.isl"

[CustomMessages]
en.AppComment=Find, download and watch films and series
fr.AppComment=Trouver, télécharger et regarder des films et des séries
es.AppComment=Buscar, descargar y ver películas y series
it.AppComment=Trovare, scaricare e guardare film e serie
de.AppComment=Filme und Serien finden, herunterladen und ansehen
pt.AppComment=Encontrar, transferir e ver filmes e séries
ptbr.AppComment=Encontrar, baixar e assistir a filmes e séries

en.AlreadyTitle=Cinearr is already installed
fr.AlreadyTitle=Cinearr est déjà installé
es.AlreadyTitle=Cinearr ya está instalado
it.AlreadyTitle=Cinearr è già installato
de.AlreadyTitle=Cinearr ist bereits installiert
pt.AlreadyTitle=O Cinearr já está instalado
ptbr.AlreadyTitle=O Cinearr já está instalado

en.AlreadyText=Cinearr %1 is installed in:%n%2%n%nTo update it, use:%n%3%n%nTo uninstall it (and reinstall it afterwards if you wish), use:%n%4
fr.AlreadyText=Cinearr %1 est installé dans :%n%2%n%nPour le mettre à jour, utilisez :%n%3%n%nPour le désinstaller (puis le réinstaller si vous le souhaitez), utilisez :%n%4
es.AlreadyText=Cinearr %1 está instalado en:%n%2%n%nPara actualizarlo, use:%n%3%n%nPara desinstalarlo (y reinstalarlo después si lo desea), use:%n%4
it.AlreadyText=Cinearr %1 è installato in:%n%2%n%nPer aggiornarlo, usa:%n%3%n%nPer disinstallarlo (e reinstallarlo poi, se vuoi), usa:%n%4
de.AlreadyText=Cinearr %1 ist installiert in:%n%2%n%nZum Aktualisieren verwenden Sie:%n%3%n%nZum Deinstallieren (und danach bei Bedarf Neuinstallieren) verwenden Sie:%n%4
pt.AlreadyText=O Cinearr %1 está instalado em:%n%2%n%nPara o atualizar, utilize:%n%3%n%nPara o desinstalar (e reinstalar depois, se pretender), utilize:%n%4
ptbr.AlreadyText=O Cinearr %1 está instalado em:%n%2%n%nPara atualizá-lo, use:%n%3%n%nPara desinstalá-lo (e reinstalá-lo depois, se desejar), use:%n%4

en.BtnUpdate=Update Cinearr
fr.BtnUpdate=Mettre à jour Cinearr
es.BtnUpdate=Actualizar Cinearr
it.BtnUpdate=Aggiorna Cinearr
de.BtnUpdate=Cinearr aktualisieren
pt.BtnUpdate=Atualizar o Cinearr
ptbr.BtnUpdate=Atualizar o Cinearr

en.BtnUninstall=Uninstall Cinearr
fr.BtnUninstall=Désinstaller Cinearr
es.BtnUninstall=Desinstalar Cinearr
it.BtnUninstall=Disinstalla Cinearr
de.BtnUninstall=Cinearr deinstallieren
pt.BtnUninstall=Desinstalar o Cinearr
ptbr.BtnUninstall=Desinstalar o Cinearr

en.AskDeleteDataTitle=Also delete the data of Cinearr?
en.AskDeleteData=Settings, list of films and series, history and logs.%n%nKeep them to find everything again after a reinstallation. Your films, series and downloads are never deleted.
en.BtnKeepData=Keep the data
en.BtnDeleteData=Delete the data
fr.AskDeleteDataTitle=Supprimer aussi les données de Cinearr ?
fr.AskDeleteData=Réglages, liste des films et des séries, historique et journaux.%n%nGardez-les pour tout retrouver après une réinstallation. Vos films, séries et téléchargements ne sont jamais supprimés.
fr.BtnKeepData=Garder les données
fr.BtnDeleteData=Supprimer les données
es.AskDeleteDataTitle=¿Borrar también los datos de Cinearr?
es.AskDeleteData=Ajustes, lista de películas y series, historial y registros.%n%nConsérvelos para recuperarlo todo tras una reinstalación. Sus películas, series y descargas nunca se borran.
es.BtnKeepData=Conservar los datos
es.BtnDeleteData=Borrar los datos
it.AskDeleteDataTitle=Eliminare anche i dati di Cinearr?
it.AskDeleteData=Impostazioni, elenco di film e serie, cronologia e registri.%n%nConservali per ritrovare tutto dopo una reinstallazione. I tuoi film, le serie e i download non vengono mai eliminati.
it.BtnKeepData=Conserva i dati
it.BtnDeleteData=Elimina i dati
de.AskDeleteDataTitle=Auch die Daten von Cinearr löschen?
de.AskDeleteData=Einstellungen, Film- und Serienliste, Verlauf und Protokolle.%n%nBehalten Sie sie, um nach einer Neuinstallation alles wiederzufinden. Ihre Filme, Serien und Downloads werden nie gelöscht.
de.BtnKeepData=Daten behalten
de.BtnDeleteData=Daten löschen
pt.AskDeleteDataTitle=Eliminar também os dados do Cinearr?
pt.AskDeleteData=Definições, lista de filmes e séries, histórico e registos.%n%nMantenha-os para recuperar tudo após uma reinstalação. Os seus filmes, séries e transferências nunca são eliminados.
pt.BtnKeepData=Manter os dados
pt.BtnDeleteData=Eliminar os dados
ptbr.AskDeleteDataTitle=Excluir também os dados do Cinearr?
ptbr.AskDeleteData=Configurações, lista de filmes e séries, histórico e registros.%n%nMantenha-os para recuperar tudo após uma reinstalação. Seus filmes, séries e downloads nunca são excluídos.
ptbr.BtnKeepData=Manter os dados
ptbr.BtnDeleteData=Excluir os dados

[Tasks]
Name: "desktopicon"; Description: "{cm:CreateDesktopIcon}"; GroupDescription: "{cm:AdditionalIcons}"

; the Cinearr player is replaced as a whole: no file of an older version stays
[InstallDelete]
Type: filesandordirs; Name: "{app}\player"

[Files]
Source: "{#SourceDir}\cinearr.exe"; DestDir: "{app}"; Flags: ignoreversion
Source: "{#SourceDir}\update.exe"; DestDir: "{app}"; Flags: ignoreversion
Source: "{#SourceDir}\uninstall.exe"; DestDir: "{app}"; Flags: ignoreversion
Source: "{#SourceDir}\LICENSE"; DestDir: "{app}"; DestName: "LICENSE.txt"; Flags: ignoreversion
Source: "{#SourceDir}\THIRD-PARTY-LICENSES.txt"; DestDir: "{app}"; Flags: ignoreversion
Source: "{#SourceDir}\player\*"; DestDir: "{app}\player"; Flags: ignoreversion recursesubdirs createallsubdirs

[Icons]
; AppUserModelID: the identity of the window of Cinearr (desktop.AppID), so
; that the taskbar groups the window with these shortcuts
Name: "{autoprograms}\Cinearr"; Filename: "{app}\cinearr.exe"; Comment: "{cm:AppComment}"; AppUserModelID: "Garmubu.Cinearr"
Name: "{autodesktop}\Cinearr"; Filename: "{app}\cinearr.exe"; Comment: "{cm:AppComment}"; Tasks: desktopicon; AppUserModelID: "Garmubu.Cinearr"

[Run]
; WebView2, which draws the window, when the computer does not have it: a
; failure does not stop the installation (Cinearr tries again when it starts)
Filename: "{app}\cinearr.exe"; Parameters: "-prepare-window"; Flags: waituntilterminated
Filename: "{app}\cinearr.exe"; Description: "{cm:LaunchProgram,Cinearr}"; Flags: nowait postinstall skipifsilent
; after an update made by update.exe (silent), Cinearr is started again
Filename: "{app}\cinearr.exe"; Flags: nowait; Check: IsUpdate

[UninstallDelete]
Type: filesandordirs; Name: "{app}\player"
Type: dirifempty; Name: "{app}"

[Code]
const
  UninstallKey = 'Software\Microsoft\Windows\CurrentVersion\Uninstall\{8F0C1C2A-6B1E-4C1B-9E55-0C1F2A9D7E31}_is1';

var
  DeleteData: Integer; { 0: ask, 1: delete, 2: keep }

{ ParamValue returns the value of a command line option "/NAME=value"
  ("" when absent, "1" for "/NAME" alone). }
function ParamValue(const Name: String): String;
var
  I: Integer;
  P: String;
begin
  Result := '';
  for I := 1 to ParamCount do
  begin
    P := ParamStr(I);
    if CompareText(P, Name) = 0 then
    begin
      Result := '1';
      Exit;
    end;
    if CompareText(Copy(P, 1, Length(Name) + 1), Name + '=') = 0 then
    begin
      Result := Copy(P, Length(Name) + 2, MaxInt);
      Exit;
    end;
  end;
end;

{ IsUpdate: run by update.exe to replace the installed version. }
function IsUpdate(): Boolean;
begin
  Result := ParamValue('/UPDATE') <> '';
end;

{ ExistingInstall returns the folder of an installation still present. }
function ExistingInstall(var Version: String): String;
var
  Dir: String;
begin
  Result := '';
  if not RegQueryStringValue(HKCU, UninstallKey, 'InstallLocation', Dir) then
    if not RegQueryStringValue(HKLM, UninstallKey, 'InstallLocation', Dir) then
      Exit;
  if not RegQueryStringValue(HKCU, UninstallKey, 'DisplayVersion', Version) then
    RegQueryStringValue(HKLM, UninstallKey, 'DisplayVersion', Version);
  Dir := RemoveBackslashUnlessRoot(Dir);
  if FileExists(AddBackslash(Dir) + 'cinearr.exe') then
    Result := Dir;
end;

{ The motto of the author, in italics on the first page of the wizard
  (the choice of the folder), in French whatever the language chosen. }
procedure InitializeWizard();
var
  Motto: TNewStaticText;
begin
  Motto := TNewStaticText.Create(WizardForm);
  Motto.Parent := WizardForm.SelectDirPage;
  Motto.Caption := '« Pour que la culture soit accessible au plus grand nombre »';
  Motto.AutoSize := False;
  Motto.WordWrap := True;
  Motto.Font.Style := [fsItalic];
  Motto.Left := WizardForm.DirEdit.Left;
  Motto.Width := WizardForm.SelectDirPage.Width - Motto.Left;
  Motto.Top := WizardForm.DirEdit.Top + WizardForm.DirEdit.Height + ScaleY(28);
  Motto.Height := ScaleY(36);
end;

function InitializeSetup(): Boolean;
var
  Dir, Version, UpdateExe, UninstallExe: String;
  Answer, Code: Integer;
begin
  Result := True;
  if IsUpdate() then
    Exit;
  Dir := ExistingInstall(Version);
  if Dir = '' then
    Exit;
  UpdateExe := AddBackslash(Dir) + 'update.exe';
  UninstallExe := AddBackslash(Dir) + 'uninstall.exe';
  Answer := TaskDialogMsgBox(CustomMessage('AlreadyTitle'),
    FmtMessage(CustomMessage('AlreadyText'), [Version, Dir, UpdateExe, UninstallExe]),
    mbInformation, MB_YESNOCANCEL, [CustomMessage('BtnUpdate'), CustomMessage('BtnUninstall')], 0);
  if Answer = IDYES then
    ShellExec('', UpdateExe, '', Dir, SW_SHOWNORMAL, ewNoWait, Code)
  else if Answer = IDNO then
    ShellExec('', UninstallExe, '', Dir, SW_SHOWNORMAL, ewNoWait, Code);
  Result := False;
end;

{ PrepareToInstall: an update ends every Cinearr still running (update.exe
  asked them to stop; one may not have answered), so that its files can be
  replaced and only the new version is open afterwards. }
{ ClosePlayer closes the Cinearr player, whose files are replaced or
  removed: asked first, so that it saves the position of the film. }
procedure ClosePlayer();
var
  Code: Integer;
begin
  if not FileExists(ExpandConstant('{app}\player\cinearr-player.exe')) then
    Exit;
  Exec(ExpandConstant('{sys}\taskkill.exe'), '/IM cinearr-player.exe', '', SW_HIDE, ewWaitUntilTerminated, Code);
  if Code = 0 then
  begin
    Sleep(1500);
    Exec(ExpandConstant('{sys}\taskkill.exe'), '/F /IM cinearr-player.exe', '', SW_HIDE, ewWaitUntilTerminated, Code);
  end;
end;

function PrepareToInstall(var NeedsRestart: Boolean): String;
var
  Code: Integer;
begin
  Result := '';
  if IsUpdate() then
    Exec(ExpandConstant('{sys}\taskkill.exe'), '/F /IM cinearr.exe', '', SW_HIDE, ewWaitUntilTerminated, Code);
  ClosePlayer();
end;

function InitializeUninstall(): Boolean;
var
  Value: String;
begin
  Result := True;
  Value := Lowercase(ParamValue('/DELETEDATA'));
  if Value = 'yes' then
    DeleteData := 1
  else if Value = 'no' then
    DeleteData := 2
  else
    DeleteData := 0;
end;

procedure CurUninstallStepChanged(CurUninstallStep: TUninstallStep);
var
  Code: Integer;
begin
  if CurUninstallStep = usUninstall then
  begin
    if DeleteData = 0 then
    begin
      { two explicit buttons, keeping the data by default: only the Delete
        button (IDYES) deletes, closing the dialog keeps everything }
      if TaskDialogMsgBox(CustomMessage('AskDeleteDataTitle'), CustomMessage('AskDeleteData'), mbConfirmation,
        MB_YESNO or MB_DEFBUTTON2, [CustomMessage('BtnDeleteData'), CustomMessage('BtnKeepData')], 0) = IDYES then
        DeleteData := 1
      else
        DeleteData := 2;
    end;
    { a running Cinearr keeps its program file open }
    Exec(ExpandConstant('{sys}\taskkill.exe'), '/F /IM cinearr.exe', '', SW_HIDE, ewWaitUntilTerminated, Code);
    ClosePlayer();
  end;
  if (CurUninstallStep = usPostUninstall) and (DeleteData = 1) then
  begin
    { the window may take a moment to release its files }
    Code := 0;
    while not DelTree(ExpandConstant('{userappdata}\Cinearr'), True, True, True)
      and DirExists(ExpandConstant('{userappdata}\Cinearr')) and (Code < 20) do
    begin
      Sleep(250);
      Code := Code + 1;
    end;
    DelTree(ExpandConstant('{app}\data'), True, True, True);
    RemoveDir(ExpandConstant('{app}'));
  end;
end;
