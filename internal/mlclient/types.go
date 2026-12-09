// Package mlclient is the Go client for the existing Python ML gRPC server.
// It owns the generated protobuf types: no pb.* value ever leaves this package.
package mlclient

// ModelInfo is the model registry metadata reported by the ML server.
type ModelInfo struct {
	Ticker               string
	ModelName            string
	ModelVersion         string
	ModelType            string
	PredictionHorizon    int32
	ClassLabels          []string
	FeatureNames         []string
	ExpectedFeatureCount int32
	TrainingDataCutoff   string
	TrainingTimestamp    string
	Available            bool
	PredictionPolicy     string
}

// Feature is one engineered, named feature value sent to the ML server.
type Feature struct {
	Name  string
	Value float64
}

// PredictRequest is the manager-facing prediction request.
type PredictRequest struct {
	Ticker              string
	Features            []Feature
	PredictionTimestamp string
}

// ClassProbability is one class probability returned by the ML server.
type ClassProbability struct {
	Label       string
	Probability float64
}

// FeatureContribution is one SHAP contribution for the predicted class.
type FeatureContribution struct {
	Feature      string
	FeatureValue float64
	ShapValue    float64
}

// ModelReference identifies the model that produced a prediction.
type ModelReference struct {
	Name              string
	Version           string
	PredictionHorizon int32
}

// PredictionExplanation carries the class-specific SHAP explanation.
type PredictionExplanation struct {
	PredictedClassShap []FeatureContribution
	FeatureValues      map[string]float64
	ShapScale          string
	ShapBaseValue      float64
}

// PredictionMetadata carries the prediction timestamp and policy metadata.
type PredictionMetadata struct {
	PredictionTimestamp string
	Experimental        bool
	PredictionPolicy    string
}

// PredictResponse is the manager-facing prediction response.
type PredictResponse struct {
	Ticker         string
	Prediction     string
	PredictedLabel string
	Probabilities  []ClassProbability
	Model          ModelReference
	Explanation    PredictionExplanation
	Metadata       PredictionMetadata
}
