package doctor

// MaxSeverity es la severidad más alta que puede emitir cada check (ADR-0006
// §5.1). Es una tabla para tests: TestMaxSeverityPerCheck comprueba que sus
// claves son config.KnownChecks, que los máximos high o superiores coinciden con
// exclrule.HighSeverityChecks y que cada check alcanza su máximo sin superarlo.
// No se usa en ejecución. Un cambio de severidad en un check obliga a tocar aquí.
var MaxSeverity = map[string]string{
	CheckOrphan:      SevLow,
	CheckMergedAlive: SevMedium,
	CheckOutdated:    SevLow,
	CheckVulnerable:  SevCritical,
	CheckBroadScopes: SevMedium,
}
