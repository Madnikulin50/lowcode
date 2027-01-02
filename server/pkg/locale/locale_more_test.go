package locale

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
	"golang.org/x/text/language"
)

func TestContext_SetAcceptLanguage(t *testing.T) {
	req := require.New(t)

	ctx := context.Background()
	tag := language.French

	ctx = SetAcceptLanguageToContext(ctx, tag)
	result := GetAcceptLanguageFromContext(ctx)
	req.Equal(tag, result)
}

func TestContext_DefaultLanguage(t *testing.T) {
	req := require.New(t)

	ctx := context.Background()
	result := GetAcceptLanguageFromContext(ctx)
	req.False(result.IsRoot())
}

func TestContext_SetContentLanguage(t *testing.T) {
	req := require.New(t)

	ctx := context.Background()
	tag := language.German

	ctx = SetContentLanguageToContext(ctx, tag)
	result := GetContentLanguageFromContext(ctx)
	req.Equal(tag, result)
}

func TestContext_DefaultContentLanguage(t *testing.T) {
	req := require.New(t)

	ctx := context.Background()
	result := GetContentLanguageFromContext(ctx)
	req.Equal(language.Und, result)
}

func TestResourceTranslation_SetLanguage(t *testing.T) {
	req := require.New(t)

	rr := ResourceTranslationSet{
		{Resource: "test", Key: "hello"},
		{Resource: "test", Key: "world"},
	}

	rr.SetLanguage(language.Spanish)

	req.Equal("es", rr[0].Lang)
	req.Equal("es", rr[1].Lang)
}

func TestResourceTranslation_ContainsForeign(t *testing.T) {
	req := require.New(t)

	native := language.English

	t.Run("all native", func(t *testing.T) {
		rr := ResourceTranslationSet{
			{Lang: "en"},
			{Lang: "en"},
		}
		req.False(rr.ContainsForeign(native))
	})

	t.Run("has foreign", func(t *testing.T) {
		rr := ResourceTranslationSet{
			{Lang: "en"},
			{Lang: "fr"},
		}
		req.True(rr.ContainsForeign(native))
	})

	t.Run("all foreign", func(t *testing.T) {
		rr := ResourceTranslationSet{
			{Lang: "de"},
			{Lang: "es"},
		}
		req.True(rr.ContainsForeign(native))
	})
}

func TestResourceTranslationIndex_FindByKey(t *testing.T) {
	req := require.New(t)

	rx := ResourceTranslationIndex{
		"hello": {Resource: "test", Key: "hello", Msg: "greeting"},
		"bye":   {Resource: "test", Key: "bye", Msg: "farewell"},
	}

	t.Run("found", func(t *testing.T) {
		rt := rx.FindByKey("hello")
		req.NotNil(rt)
		req.Equal("greeting", rt.Msg)
	})

	t.Run("not found", func(t *testing.T) {
		rt := rx.FindByKey("missing")
		req.Nil(rt)
	})
}

func TestContentID(t *testing.T) {
	req := require.New(t)

	req.Equal(uint64(42), ContentID(42, 0))
	req.Equal(uint64(1), ContentID(0, 1))
	req.Equal(uint64(100), ContentID(0, 100))
	req.Equal(uint64(42), ContentID(42, 5))
}

func TestStatic(t *testing.T) {
	req := require.New(t)

	svc := Static()
	req.NotNil(svc)
	req.NotNil(svc.set)
}

func TestGlobal(t *testing.T) {
	req := require.New(t)

	// Global should return nil if not set
	req.Nil(Global())

	// After setting
	svc := Static()
	SetGlobal(svc)
	req.Equal(svc, Global())
}

func TestService_SupportedLang(t *testing.T) {
	req := require.New(t)

	svc := Static()
	req.False(svc.SupportedLang(language.French))
}

func TestService_Default(t *testing.T) {
	req := require.New(t)

	svc := Static()
	req.Nil(svc.Default())
}

func TestService_Tags(t *testing.T) {
	req := require.New(t)

	svc := Static()
	req.Empty(svc.Tags())
}

func TestService_HasLanguage(t *testing.T) {
	req := require.New(t)

	svc := Static()
	req.False(svc.HasLanguage(language.French))
}

func TestService_HasApplication(t *testing.T) {
	req := require.New(t)

	svc := Static()
	req.False(svc.HasApplication(language.English, "test-app"))
}

func TestService_NS(t *testing.T) {
	req := require.New(t)

	svc := Static()
	ctx := context.Background()
	ns := svc.NS(ctx, "namespace")
	result := ns("key")
	req.Equal("key", result)
}

func TestService_T(t *testing.T) {
	req := require.New(t)

	svc := Static()
	ctx := context.Background()
	result := svc.T(ctx, "namespace", "key")
	req.Equal("key", result)
}

func TestService_TFor(t *testing.T) {
	req := require.New(t)

	svc := Static()
	result := svc.TFor(language.English, "namespace", "key")
	req.Equal("key", result)
}

func TestService_TResource(t *testing.T) {
	req := require.New(t)

	svc := Static()
	ctx := context.Background()
	result := svc.TResource(ctx, "namespace", "key")
	req.Equal("", result)
}

func TestService_TResourceFor(t *testing.T) {
	req := require.New(t)

	svc := Static()
	result := svc.TResourceFor(language.English, "namespace", "key")
	req.Equal("", result)
}

func TestService_ResourceTranslations(t *testing.T) {
	req := require.New(t)

	svc := Static()
	result := svc.ResourceTranslations(language.English, "resource")
	req.Empty(result)
}

func TestService_List(t *testing.T) {
	req := require.New(t)

	svc := Static()
	req.Empty(svc.List())
}

func TestService_LocalizedList(t *testing.T) {
	req := require.New(t)

	svc := Static()
	ctx := context.Background()
	result := svc.LocalizedList(ctx)
	req.Empty(result)
}

func TestService_EncodeExternal(t *testing.T) {
	req := require.New(t)

	svc := Static()
	result := svc.EncodeExternal(nil, "app")
	req.NoError(result)
}

func TestService_BindStore(t *testing.T) {
	req := require.New(t)

	svc := Static()
	svc.BindStore(nil)
}

// Nil service tests
func TestNilService_SupportedLang(t *testing.T) {
	req := require.New(t)
	var svc *service
	req.False(svc.SupportedLang(language.English))
}

func TestNilService_Default(t *testing.T) {
	req := require.New(t)
	var svc *service
	req.Nil(svc.Default())
}

func TestNilService_Tags(t *testing.T) {
	req := require.New(t)
	var svc *service
	req.Empty(svc.Tags())
}

func TestNilService_HasLanguage(t *testing.T) {
	req := require.New(t)
	var svc *service
	req.False(svc.HasLanguage(language.English))
}

func TestNilService_HasApplication(t *testing.T) {
	req := require.New(t)
	var svc *service
	req.False(svc.HasApplication(language.English, "app"))
}

func TestNilService_NS(t *testing.T) {
	req := require.New(t)
	var svc *service
	ctx := context.Background()
	req.Equal("key", svc.NS(ctx, "ns")("key"))
}

func TestNilService_T(t *testing.T) {
	req := require.New(t)
	var svc *service
	ctx := context.Background()
	req.Equal("key", svc.T(ctx, "ns", "key"))
}

func TestNilService_TFor(t *testing.T) {
	req := require.New(t)
	var svc *service
	req.Equal("key", svc.TFor(language.English, "ns", "key"))
}

func TestNilService_TResource(t *testing.T) {
	req := require.New(t)
	var svc *service
	ctx := context.Background()
	req.Equal("", svc.TResource(ctx, "ns", "key"))
}

func TestNilService_TResourceFor(t *testing.T) {
	req := require.New(t)
	var svc *service
	req.Equal("", svc.TResourceFor(language.English, "ns", "key"))
}

func TestNilService_ResourceTranslations(t *testing.T) {
	req := require.New(t)
	var svc *service
	req.Empty(svc.ResourceTranslations(language.English, "resource"))
}

func TestNilService_List(t *testing.T) {
	req := require.New(t)
	var svc *service
	req.Empty(svc.List())
}

func TestNilService_LocalizedList(t *testing.T) {
	req := require.New(t)
	var svc *service
	ctx := context.Background()
	req.Empty(svc.LocalizedList(ctx))
}

func TestNilService_EncodeExternal(t *testing.T) {
	req := require.New(t)
	var svc *service
	req.NoError(svc.EncodeExternal(nil, "app"))
}

func TestNilService_BindStore(t *testing.T) {
	req := require.New(t)
	var svc *service
	svc.BindStore(nil)
}
