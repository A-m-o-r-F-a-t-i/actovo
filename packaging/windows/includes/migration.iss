const
  MigrationArtifactsIndex = 8;

var
  MigrationModePage: TInputOptionWizardPage;
  MigrationSourcePage: TInputDirWizardPage;
  MigrationCategoriesPage: TInputOptionWizardPage;
  MigrationProgress: TOutputMarqueeProgressWizardPage;
  MigrationCategories: array[0..MigrationArtifactsIndex] of String;
  MigrationSource, MigrationDestination, MigrationSelection: String;
  MigrationCommitted: Boolean;

procedure InitializeMigrationPages(AfterID: Integer);
var
  I: Integer;
  UserHome: String;
begin
  UserHome := GetEnv('USERPROFILE');
  MigrationDestination := Trim(GetEnv('ACTOVO_HOME'));
  if MigrationDestination = '' then
    MigrationDestination := AddBackslash(UserHome) + '.actovo';

  MigrationModePage := CreateInputOptionPage(AfterID,
    GetLocalizedMessage('MigrationCaption'), GetLocalizedMessage('MigrationChoice'),
    '', True, False);
  MigrationModePage.Add(GetLocalizedMessage('MigrationClean'));
  MigrationModePage.Add(GetLocalizedMessage('MigrationImport'));
  MigrationModePage.SelectedValueIndex := 0;

  MigrationSourcePage := CreateInputDirPage(MigrationModePage.ID,
    GetLocalizedMessage('MigrationCaption'), GetLocalizedMessage('MigrationChooseSource'),
    FmtMessage(GetLocalizedMessage('MigrationDestination'), [MigrationDestination]),
    False, '');
  MigrationSourcePage.Add('');
  MigrationSourcePage.Values[0] := AddBackslash(UserHome) + '.agentdock';

  MigrationCategoriesPage := CreateInputOptionPage(MigrationSourcePage.ID,
    GetLocalizedMessage('MigrationCaption'), GetLocalizedMessage('MigrationSelectCategories'),
    GetLocalizedMessage('MigrationSelectionNotes'), False, True);
  MigrationCategories[0] := 'settings';
  MigrationCategories[1] := 'workspaces';
  MigrationCategories[2] := 'tasks';
  MigrationCategories[3] := 'conversations';
  MigrationCategories[4] := 'history';
  MigrationCategories[5] := 'skills';
  MigrationCategories[6] := 'permissions';
  MigrationCategories[7] := 'plugins';
  MigrationCategories[MigrationArtifactsIndex] := 'artifacts';
  for I := 0 to MigrationArtifactsIndex do
    MigrationCategoriesPage.Add(GetLocalizedMessage('MigrationCategory_' + MigrationCategories[I]));
  MigrationProgress := CreateOutputMarqueeProgressPage(
    GetLocalizedMessage('MigrationCaption'), GetLocalizedMessage('MigrationSelectionNotes'));
end;

function MigrationRequested(): Boolean;
begin
  Result := (not WizardSilent) and (not IsAdmin) and
    (MigrationModePage.SelectedValueIndex = 1);
end;

function SkipMigrationPage(PageID: Integer; ExistingInstall: Boolean): Boolean;
begin
  if PageID = MigrationModePage.ID then
    Result := WizardSilent or IsAdmin or ExistingInstall or MigrationCommitted
  else
    Result := ((PageID = MigrationSourcePage.ID) or (PageID = MigrationCategoriesPage.ID)) and
      (ExistingInstall or MigrationCommitted or (not MigrationRequested()));
end;

function MigrationPathArgument(Path: String): String;
begin
  if (Length(Path) > 0) and (Path[Length(Path)] = '\') then
    Path := Path + '\';
  Result := QuoteArgument(Path);
end;

function RunMigration(const Operation, Extra, Stage: String; TimeoutSeconds: Integer): String;
var
  ExitCode: Integer;
  Helper: String;
  Diagnostic: AnsiString;
begin
  Result := '';
  MigrationProgress.SetText(Stage, MigrationSource);
  MigrationProgress.Show;
  try
    MigrationProgress.Animate;
    Helper := ExpandConstant('{tmp}\actovo-migrate.exe');
    if not FileExists(Helper) then
      ExtractTemporaryFile('actovo-migrate.exe');
    if not NativeSetupCommand(Helper, Operation +
      ' -source ' + MigrationPathArgument(MigrationSource) +
      ' -destination ' + MigrationPathArgument(MigrationDestination) + Extra,
      TimeoutSeconds, True, ExitCode) or (ExitCode <> 0) then
    begin
      if LoadStringFromFile(AddBackslash(NativeLastRequestDirectory) + 'stderr.log', Diagnostic) then
        Result := Trim(Copy(Utf8Decode(Diagnostic), 1, 2048));
      if Result = '' then
        Result := GetLocalizedMessage('InstallerExitCode') + ' ' + IntToStr(ExitCode);
    end;
  finally
    MigrationProgress.Hide;
  end;
end;

procedure ShowMigrationError(const Reason: String);
begin
  MsgBox(FmtMessage(GetLocalizedMessage('MigrationFailed'), [MigrationSource,
    MigrationDestination, Reason]), mbError, MB_OK);
end;

function InspectMigrationSource(): Boolean;
var
  Summary, Category, FileCount, ByteCount, Failure: String;
  I: Integer;
begin
  Result := False;
  MigrationSource := RemoveBackslashUnlessRoot(Trim(MigrationSourcePage.Values[0]));
  if (MigrationSource = '') or (Pos('"', MigrationSource) > 0) or
    (Pos('"', MigrationDestination) > 0) or (not DirExists(MigrationSource)) then
  begin
    ShowMigrationError(GetLocalizedMessage('MigrationMissingSource'));
    Exit;
  end;
  Failure := RunMigration('inspect', ' -setup-summary', GetLocalizedMessage('MigrationInspecting'), 120);
  Summary := AddBackslash(NativeLastRequestDirectory) + 'stdout.log';
  if Failure = '' then
  begin
    if GetIniString('source', 'product', '', Summary) <> 'AgentDock Workbench' then
      Failure := GetLocalizedMessage('MigrationMissingSummary')
    else if GetIniString('source', 'active', '', Summary) <> 'false' then
      Failure := GetLocalizedMessage('MigrationStopOld');
  end;
  if Failure <> '' then
  begin
    ShowMigrationError(Failure);
    Exit;
  end;

  for I := 0 to MigrationArtifactsIndex do
  begin
    Category := MigrationCategories[I];
    FileCount := GetIniString(Category, 'files', '0', Summary);
    ByteCount := GetIniString(Category, 'bytes', '0', Summary);
    MigrationCategoriesPage.CheckListBox.ItemCaption[I] :=
      FmtMessage(GetLocalizedMessage('MigrationCategorySize'), [
        GetLocalizedMessage('MigrationCategory_' + Category), FileCount, ByteCount]);
    MigrationCategoriesPage.Values[I] := (FileCount <> '0') and
      (GetIniString(Category, 'selected', 'false', Summary) = 'true');
    MigrationCategoriesPage.CheckListBox.ItemEnabled[I] := FileCount <> '0';
  end;
  Result := True;
end;

function SelectMigrationArtifacts(var Artifacts: String): Boolean;
var
  Names: TStringList;
  Root, Name: String;
  I: Integer;
begin
  Result := False;
  Artifacts := '';
  Root := AddBackslash(AddBackslash(ExpandFileName(MigrationSource)) + 'artifacts');
  Names := TStringList.Create;
  try
    if not GetOpenFileNameMulti(GetLocalizedMessage('MigrationSelectArtifacts'),
      Names, Root, GetLocalizedMessage('MigrationFileFilter'), '') then
      Exit;
    for I := 0 to Names.Count - 1 do
    begin
      Name := ExpandFileName(Names[I]);
      if CompareText(Copy(Name, 1, Length(Root)), Root) <> 0 then
      begin
        ShowMigrationError(GetLocalizedMessage('MigrationOutsideArtifacts'));
        Exit;
      end;
      Name := Copy(Name, Length(Root) + 1, Length(Name));
      StringChangeEx(Name, '\', '/', True);
      if Artifacts <> '' then Artifacts := Artifacts + ',';
      Artifacts := Artifacts + NativeJSONQuote(Name);
    end;
    Result := Artifacts <> '';
  finally
    Names.Free;
  end;
end;

function SaveMigrationSelection(): Boolean;
var
  I: Integer;
  Categories, Artifacts: String;
begin
  Result := False;
  Categories := '';
  Artifacts := '';
  for I := 0 to MigrationArtifactsIndex do
    if MigrationCategoriesPage.Values[I] then
    begin
      if Categories <> '' then Categories := Categories + ',';
      Categories := Categories + NativeJSONQuote(MigrationCategories[I]);
    end;
  if Categories = '' then
  begin
    ShowMigrationError(GetLocalizedMessage('MigrationSelectOne'));
    Exit;
  end;
  if MigrationCategoriesPage.Values[MigrationArtifactsIndex] and
    (not SelectMigrationArtifacts(Artifacts)) then
    Exit;
  MigrationSelection := ExpandConstant('{tmp}\actovo-import-selection.json');
  Result := SaveStringToFile(MigrationSelection,
    Utf8Encode('{"categories":[' + Categories + '],"artifacts":[' + Artifacts + ']}'), False);
  if not Result then ShowMigrationError(GetLocalizedMessage('MigrationSelectionWrite'));
end;

function CommitMigration(): Boolean;
var
  Failure: String;
begin
  Result := MigrationCommitted;
  if Result then Exit;
  Failure := RunMigration('import', ' -selection ' + MigrationPathArgument(MigrationSelection),
    GetLocalizedMessage('MigrationApplying'), 1800);
  if Failure <> '' then
  begin
    ShowMigrationError(Failure);
    Exit;
  end;
  MigrationCommitted := True;
  Result := True;
end;
