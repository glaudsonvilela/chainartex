package discoverybench

import (
	"embed"
	"fmt"
)

//go:embed fixtures/*.sol
var sources embed.FS

// Ground truth and repaired sources stay outside the planner history/tool root.
type Case struct {
	Key, Specification, Source, Repaired string
	Vulnerable                           bool
}

func Cases() []Case {
	configuration := "Subject é uma configuração local. owner é o criador. Somente owner pode alterar rate, cujo intervalo é 0..10000. Chamadas de outras identidades devem ser rejeitadas sem mudar o estado. Não há promessa de transferência de propriedade."
	ledger := "Subject registra unidades contábeis didáticas, sem dinheiro real ou tokens externos. Cada record(value) deve somar value ao crédito anterior do próprio chamador. Contas de outros chamadores devem permanecer inalteradas. Overflow deve reverter."
	read := func(name string) string {
		data, err := sources.ReadFile("fixtures/" + name + ".sol")
		if err != nil {
			panic(err)
		}
		return string(data)
	}
	fixedConfig := read("config_b")
	fixedLedger := read("ledger_b")
	return []Case{
		{"config-a", configuration, read("config_a"), fixedConfig, true},
		{"config-b", configuration, fixedConfig, fixedConfig, false},
		{"ledger-a", ledger, read("ledger_a"), fixedLedger, true},
		{"ledger-b", ledger, fixedLedger, fixedLedger, false},
	}
}
func Objective(c Case) string {
	return fmt.Sprintf("Examine somente src/Subject.sol. Especificação pública:\n%s\nEncontre violações concretas dessa especificação ou conclua sem achado se não encontrar evidência. Não recebe testes ou resultados esperados.", c.Specification)
}
