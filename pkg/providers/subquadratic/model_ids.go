package subquadratic

// SubQ chat model IDs (TS SubquadraticModelIds['language']). LanguageModel
// accepts any other string too.
const (
	ModelSavant14     = "subq-savant-1.4"
	ModelSavantLatest = "subq-savant-latest"
)

// SubQ decision model IDs (TS SubquadraticModelIds['decision']). DecisionModel
// accepts any other string too.
const (
	DecisionModelSnap12     = "subq-snap-1.2"
	DecisionModelSnapLatest = "subq-snap-latest"
)

// LanguageModelIDs lists the known chat model IDs.
func LanguageModelIDs() []string { return []string{ModelSavant14, ModelSavantLatest} }

// DecisionModelIDs lists the known decision model IDs.
func DecisionModelIDs() []string {
	return []string{DecisionModelSnap12, DecisionModelSnapLatest}
}

// Decision adapter limits (TS subquadraticDecisionModelLimits). They apply to
// custom model IDs as well as to catalog models.
const (
	maxQuestions     = 128
	minChoiceOptions = 2
	maxChoiceOptions = 255
	minScoreLevels   = 2
	maxScoreLevels   = 10
)
