# AGENTS.md - ATEMTallyServer

Escopo estrito do projeto **ATEMTallyServer** (`Softwares/ATEMTallyServer`).

## Documentacao Local Obrigatoria
- Leia antes de editar: `./IARef/Brain.md`, `./IARef/Tasks.md`, `./IARef/Design.md`, `./IARef/DataModel.md`
- Atualize `./IARef/Tasks.md` / `./IARef/Brain.md` (ou `./Tasks.md` / `./BRAIN.md` se aplicavel) ao concluir alteracoes.

## Regras de Isolamento & Google Drive
- **Zero Contaminacao Cruzada:** Nao importe, copie ou infira schemas, regras de negocio, LUTs ou UI de outros projetos do workspace.
- **Builds Isolados:** Execute compilacoes, testes e instalacoes de dependencias (`npm`, `pip`, `flutter`, `go`, `dotnet`) fora do Google Drive, em `C:\Temp` ou `%TEMP%` (use `build.ps1`/`build.py` quando disponivel).
