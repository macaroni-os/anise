/*
Copyright © 2019-2026 Macaroni OS Linux
See AUTHORS and LICENSE for the license details and contributors.
*/

package pkg

type AnnotationKey string

const (
	ConfigProtectAnnnotation    AnnotationKey = "config_protect"
	ConfigProtectMaskAnnotation AnnotationKey = "config_protect_mask"
	SubsetsAnnotation           AnnotationKey = "subsets"
)
