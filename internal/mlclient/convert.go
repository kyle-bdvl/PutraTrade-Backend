package mlclient

import (
	"putra-trade/internal/errs"
	"putra-trade/internal/mlclient/pb"
)

// classLabelString converts a protobuf class label into its canonical string
// form by enum name. Integer values are never persisted or exposed.
func classLabelString(label pb.ClassLabel) (string, error) {
	switch label.String() {
	case "STILL":
		return "STILL", nil
	case "UP":
		return "UP", nil
	case "DOWN":
		return "DOWN", nil
	case "CLASS_LABEL_UNSPECIFIED":
		return "", errs.Internal("ml server returned an unspecified class label")
	default:
		return "", errs.Internal("ml server returned an unknown class label")
	}
}

// modelInfoFromProto converts the protobuf model metadata into mlclient types.
func modelInfoFromProto(info *pb.ModelInfo) (ModelInfo, error) {
	if info == nil {
		return ModelInfo{}, errs.Internal("ml server returned empty model info")
	}

	labels := make([]string, 0, len(info.GetClassLabels()))
	for _, label := range info.GetClassLabels() {
		value, err := classLabelString(label)
		if err != nil {
			return ModelInfo{}, err
		}
		labels = append(labels, value)
	}

	featureNames := make([]string, 0, len(info.GetFeatureNames()))
	featureNames = append(featureNames, info.GetFeatureNames()...)

	return ModelInfo{
		Ticker:               info.GetTicker(),
		ModelName:            info.GetModelName(),
		ModelVersion:         info.GetModelVersion(),
		ModelType:            info.GetModelType(),
		PredictionHorizon:    info.GetPredictionHorizon(),
		ClassLabels:          labels,
		FeatureNames:         featureNames,
		ExpectedFeatureCount: info.GetExpectedFeatureCount(),
		TrainingDataCutoff:   info.GetTrainingDataCutoff(),
		TrainingTimestamp:    info.GetTrainingTimestamp(),
		Available:            info.GetAvailable(),
		PredictionPolicy:     info.GetPredictionPolicy(),
	}, nil
}

// predictResponseFromProto converts the protobuf prediction into mlclient
// types, validating every class label it encounters.
func predictResponseFromProto(resp *pb.PredictResponse) (PredictResponse, error) {
	if resp == nil {
		return PredictResponse{}, errs.Internal("ml server returned an empty prediction")
	}

	prediction, err := classLabelString(resp.GetPrediction())
	if err != nil {
		return PredictResponse{}, err
	}

	probabilities := make([]ClassProbability, 0, len(resp.GetProbabilities()))
	for _, p := range resp.GetProbabilities() {
		if p == nil {
			continue
		}
		label, err := classLabelString(p.GetLabel())
		if err != nil {
			return PredictResponse{}, err
		}
		probabilities = append(probabilities, ClassProbability{
			Label:       label,
			Probability: p.GetProbability(),
		})
	}

	var model ModelReference
	if ref := resp.GetModel(); ref != nil {
		model = ModelReference{
			Name:              ref.GetName(),
			Version:           ref.GetVersion(),
			PredictionHorizon: ref.GetPredictionHorizon(),
		}
	}

	explanation := PredictionExplanation{
		PredictedClassShap: []FeatureContribution{},
		FeatureValues:      map[string]float64{},
	}
	if exp := resp.GetExplanation(); exp != nil {
		contributions := make([]FeatureContribution, 0, len(exp.GetPredictedClassShap()))
		for _, c := range exp.GetPredictedClassShap() {
			if c == nil {
				continue
			}
			contributions = append(contributions, FeatureContribution{
				Feature:      c.GetFeature(),
				FeatureValue: c.GetFeatureValue(),
				ShapValue:    c.GetShapValue(),
			})
		}
		values := map[string]float64{}
		for key, value := range exp.GetFeatureValues() {
			values[key] = value
		}
		explanation = PredictionExplanation{
			PredictedClassShap: contributions,
			FeatureValues:      values,
			ShapScale:          exp.GetShapScale(),
			ShapBaseValue:      exp.GetShapBaseValue(),
		}
	}

	var metadata PredictionMetadata
	if meta := resp.GetMetadata(); meta != nil {
		metadata = PredictionMetadata{
			PredictionTimestamp: meta.GetPredictionTimestamp(),
			Experimental:        meta.GetExperimental(),
			PredictionPolicy:    meta.GetPredictionPolicy(),
		}
	}

	return PredictResponse{
		Ticker:         resp.GetTicker(),
		Prediction:     prediction,
		PredictedLabel: resp.GetPredictedLabel(),
		Probabilities:  probabilities,
		Model:          model,
		Explanation:    explanation,
		Metadata:       metadata,
	}, nil
}
