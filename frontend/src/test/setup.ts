import { MotionGlobalConfig } from "motion/react";

// Skip WAAPI animations in unit tests (happy-dom rejects animation.finished on cancel).
MotionGlobalConfig.skipAnimations = true;
