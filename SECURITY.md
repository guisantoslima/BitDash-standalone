# Política de segurança

## Versões com suporte

| Versão | Suporte |
| --- | --- |
| `main` (v0 e v1 em desenvolvimento) | ✅ |
| Qualquer cópia antiga do código | ❌: atualize para a `main` |

## ⚠️ Não existe .exe oficial para download

O BitDash **não distribui executável pronto**: nada nas Releases, nada nos
artefatos do GitHub Actions, nada em site, grupo ou rede social. O único jeito
oficial de rodar o app é clonar este repositório e gerar a build na sua máquina
(veja [Início rápido](README.md#-início-rápido)).

- Qualquer `.exe` oferecido por terceiros **não é oficial**: pode conter
  malware feito para roubar carteiras de cripto. Não execute.
- O CI compila o código em todo PR só para provar que a build passa. Ele
  publica o **SHA-256** dos binários no resumo do run, para conferência, mas
  nunca o binário.
- O `.exe` que você gera não é assinado, então o Windows SmartScreen pode
  avisar na primeira abertura. Esse aviso é esperado **só** para o binário que
  você mesmo compilou a partir do código.

### Encontrou um BitDash falso?

Abra uma [issue](https://github.com/guisantoslima/BitDash-standalone/issues/new)
com o título `Binário falso: <onde>` e o link de onde ele está sendo oferecido.
Não anexe o arquivo.

## Reportar uma vulnerabilidade

Use o reporte privado do GitHub: aba **Security → Report a vulnerability**
deste repositório. Não abra issue pública para falhas no cofre, na
criptografia ou que exponham dados.

- Resposta inicial em até 7 dias.
- Se a falha for confirmada, a correção entra na `main` e o reporte é
  creditado (se você quiser).
- Se não for considerada vulnerabilidade, explicamos o motivo no próprio
  reporte.

## O que o cofre protege (resumo)

- Os dados ficam em `BitDashData/bitdash.vault.zip`, cifrados com AES-256
  (WinZip AE-2). Sem a senha, o arquivo não abre.
- O servidor escuta só em `127.0.0.1`.
- Enquanto o app está desbloqueado, existe uma cópia em claro do banco em
  `BitDashData/temp/`. Quem tiver acesso à sua conta do sistema nesse momento
  consegue lê-la.
- Não existe recuperação de senha.
