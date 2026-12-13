package mlclient

import (
	"testing"

	"putra-trade/internal/errs"
	"putra-trade/internal/mlclient/pb"
)

func TestClassLabelString(t *testing.T) {
	tests := []struct {
		label   pb.ClassLabel
		want    string
		wantErr bool
	}{
		{pb.ClassLabel_STILL, "STILL", false},
		{pb.ClassLabel_UP, "UP", false},
		{pb.ClassLabel_DOWN, "DOWN", false},
		{pb.ClassLabel_CLASS_LABEL_UNSPECIFIED, "", true},
		{pb.ClassLabel(99), "", true},
	}

	for _, tt := range tests {
		got, err := classLabelString(tt.label)
		if tt.wantErr {
			if classified, ok := errs.Classified(err); err == nil || !ok || classified.Kind != errs.KindInternal {
				t.Errorf("classLabelString(%v) error = %v, want internal error", tt.label, err)
			}
			continue
		}
		if err != nil {
			t.Errorf("classLabelString(%v) error = %v", tt.label, err)
			continue
		}
		if got != tt.want {
			t.Errorf("classLabelString(%v) = %q, want %q", tt.label, got, tt.want)
		}
	}
}

func TestModelInfoFromProto(t *testing.T) {
	info, err := modelInfoFromProto(&pb.ModelInfo{
		Ticker:               "1155.KL",
		ModelName:            "maybank_xgb",
		ModelVersion:         "1.0.0",
		ModelType:            "xgboost",
		PredictionHorizon:    5,
		ClassLabels:          []pb.ClassLabel{pb.ClassLabel_UP, pb.ClassLabel_DOWN, pb.ClassLabel_STILL},
		FeatureNames:         []string{"rsi_14", "macd"},
		ExpectedFeatureCount: 2,
		Available:            true,
		PredictionPolicy:     "argmax",
	})
	if err != nil {
		t.Fatalf("modelInfoFromProto() error = %v", err)
	}
	if info.ModelName != "maybank_xgb" || info.PredictionHorizon != 5 {
		t.Errorf("unexpected info: %+v", info)
	}
	if len(info.ClassLabels) != 3 || info.ClassLabels[0] != "UP" {
		t.Errorf("class labels = %v", info.ClassLabels)
	}
	if len(info.FeatureNames) != 2 || info.FeatureNames[1] != "macd" {
		t.Errorf("feature names = %v", info.FeatureNames)
	}
}

func TestModelInfoFromProtoRejectsUnspecifiedClass(t *testing.T) {
	_, err := modelInfoFromProto(&pb.ModelInfo{
		Ticker:      "1155.KL",
		ClassLabels: []pb.ClassLabel{pb.ClassLabel_CLASS_LABEL_UNSPECIFIED},
	})
	if classified, ok := errs.Classified(err); !ok || classified.Kind != errs.KindInternal {
		t.Fatalf("error = %v, want internal", err)
	}
}

func TestPredictResponseFromProto(t *testing.T) {
	resp, err := predictResponseFromProto(&pb.PredictResponse{
		Ticker:         "1155.KL",
		Prediction:     pb.ClassLabel_UP,
		PredictedLabel: "UP",
		Probabilities: []*pb.ClassProbability{
			{Label: pb.ClassLabel_UP, Probability: 0.6},
			{Label: pb.ClassLabel_DOWN, Probability: 0.25},
			{Label: pb.ClassLabel_STILL, Probability: 0.15},
		},
		Model: &pb.ModelReference{Name: "maybank_xgb", Version: "1.0.0", PredictionHorizon: 5},
		Explanation: &pb.PredictionExplanation{
			PredictedClassShap: []*pb.FeatureContribution{
				{Feature: "rsi_14", FeatureValue: 61.2, ShapValue: 0.18},
			},
			FeatureValues: map[string]float64{"rsi_14": 61.2},
			ShapScale:     "raw_class_margin",
			ShapBaseValue: 0.33,
		},
		Metadata: &pb.PredictionMetadata{
			PredictionTimestamp: "2026-11-20T00:00:00Z",
			Experimental:        true,
			PredictionPolicy:    "argmax",
		},
	})
	if err != nil {
		t.Fatalf("predictResponseFromProto() error = %v", err)
	}
	if resp.Prediction != "UP" || resp.PredictedLabel != "UP" {
		t.Errorf("prediction = %q/%q", resp.Prediction, resp.PredictedLabel)
	}
	if len(resp.Probabilities) != 3 || resp.Probabilities[0].Label != "UP" {
		t.Errorf("probabilities = %v", resp.Probabilities)
	}
	if resp.Model.Name != "maybank_xgb" || resp.Model.PredictionHorizon != 5 {
		t.Errorf("model = %+v", resp.Model)
	}
	if len(resp.Explanation.PredictedClassShap) != 1 || resp.Explanation.PredictedClassShap[0].Feature != "rsi_14" {
		t.Errorf("explanation = %+v", resp.Explanation)
	}
	if resp.Explanation.FeatureValues["rsi_14"] != 61.2 {
		t.Errorf("feature values = %v", resp.Explanation.FeatureValues)
	}
	if resp.Metadata.PredictionTimestamp != "2026-11-20T00:00:00Z" || !resp.Metadata.Experimental {
		t.Errorf("metadata = %+v", resp.Metadata)
	}
}

func TestPredictResponseFromProtoRejectsUnknownClass(t *testing.T) {
	_, err := predictResponseFromProto(&pb.PredictResponse{
		Ticker:     "1155.KL",
		Prediction: pb.ClassLabel_CLASS_LABEL_UNSPECIFIED,
	})
	if classified, ok := errs.Classified(err); !ok || classified.Kind != errs.KindInternal {
		t.Fatalf("error = %v, want internal", err)
	}
}
