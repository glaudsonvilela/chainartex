# Radar: filtro de reservas e verificação local

O padrão agora é `liquidity_mode=reserve_usdc`, com `min_reserve_usdc=1000`.
O valor USD informado pelo agregador não aprova um pool nesse modo. A consulta
não classifica vulnerabilidades e não abre auditorias externas.

## Evidência exigida

- Rede RPC corresponde à rede selecionada; bloco com no máximo 180 segundos.
- Chamadas vinculadas ao mesmo hash de bloco canônico (EIP-1898).
- Fábrica Uniswap V2 reconhecida, token0/token1 correspondentes ao token apresentado
  e USDC nativo, e `getPair` da fábrica confirmando o endereço do pool.
- Decimais do USDC conferidos; reservas não nulas e saldos de ambos os tokens
  pelo menos iguais às respectivas reservas.
- Mínimo aplicado à reserva registrada de USDC com inteiros de precisão arbitrária.
  Doações que aumentam balanceOf sem atualizar reservas não aumentam esse valor.

As unidades de USDC não são convertidas para USD. O contrato do outro token pode
restringir transferências ou informar um saldo enganoso; esta checagem não comprova
venda, preço executável, profundidade para uma ordem, segurança ou estabilidade
futura da liquidez. A reserva pode desaparecer após o bloco observado.

## Suporte e exclusões

Primeira versão: Uniswap V2 com USDC nativo em Ethereum, Arbitrum, Base, Optimism e
Polygon. BSC, USDT, WETH, tokens bridged, Sushi/Pancake, V3, V4 e outras fábricas
não passam por esse verificador. Não são rotulados como liquidez falsa: são sem
suporte. Ausência de resposta/RPC incompatível/timeout/bloco antigo é indeterminado.
Reservas zeradas, inconsistentes ou abaixo do mínimo têm motivos separados.

O modo opcional `reported` mantém o filtro USD reportado, explicitamente sem
confirmação. A coleta depende das páginas de novos pools/perfis disponibilizadas
pelos agregadores; não cobre todo o mercado. Há limite de 32 relatos examinados e
limite de linhas apresentadas. O resumo informa recebidos, examinados, não
examinados, aprovados e exclusões. Zero aprovados não significa zero liquidez na
rede. Fontes diferentes continuam registros separados.

Endereços revisados em 29/11/2026:
- [Uniswap V2 deployments](https://developers.uniswap.org/docs/protocols/v2/deployments)
- [Circle USDC addresses](https://developers.circle.com/stablecoins/usdc-contract-addresses)

## Botão de segurança

“Abrir verificação de segurança” abre o formulário da cópia local/autorizada.
O nome do resultado é apenas referência visual. Endereço, chain, RPC e metadados
do pool não são encaminhados como alvo. O operador informa caminho absoluto de
projeto/arquivo Solidity existente no servidor e declara autorização antes de
iniciar. O endpoint `/api/local-verifications` aceita apenas `path` e `authorized`,
recusa URLs/endereços on-chain e cria uma missão local limitada a 14 turnos e
120 mil tokens, sem hunt. Usa o motor normal de análise local, não o perfil fechado
do benchmark; a checagem de caminho não é um sandbox de sistema operacional.

## Validação

Regressões inteiramente simuladas: reserva suficiente, limiar exato, doações,
falhas em cada chamada RPC, rede errada, bloco antigo, fábrica não reconhecida,
token falso, par não confirmado, reservas zeradas, saldo inferior à reserva,
resposta malformada e pool sem suporte. Alegação USD alta não promove nenhuma
falha a aprovação. Verificação local recusa alvos remotos, caminho inexistente e
falta de autorização; não propaga RPC/chain/hunt.

Suíte Go completa, regressões com race e builds Go/Next.js/TypeScript aprovados.
Nenhum resultado comparativo de precisão ou descoberta em contratos reais foi
medido nesta etapa. Nenhuma auditoria externa ou transação real foi usada no teste.

## Rede automática no chat

Novas conversas começam com “Detectar rede”. O endpoint puro `/api/chat/network`
mostra uma prévia sem criar missão nem consultar RPC/provedor. A criação usa o
mesmo resolvedor. Nomes explícitos e hosts exatos de exploradores suportados
identificam Ethereum, Arbitrum, Base, Optimism, Polygon e BSC. Várias redes,
conflito com seleção manual, testnets não suportadas ou apenas endereço/hash sem
rede não recebem fallback silencioso para Ethereum. Endereço EVM não identifica
rede. Não há busca de alvos entre redes. Anexos não fornecem instruções de seleção;
a mensagem do usuário é a fonte. Caminhos locais não exigem rede. Missões já
criadas mantêm o contexto existente.
