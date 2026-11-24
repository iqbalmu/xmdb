package tui

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/iqbalmu/xmdb/internal/state"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

func openMongoClient(ctx context.Context, dbState *state.Database) (*mongo.Client, *mongo.Database, error) {
	u := url.URL{
		Scheme: "mongodb",
		User:   url.UserPassword("root", dbState.RootPassword),
		Host:   net.JoinHostPort("127.0.0.1", strconv.Itoa(dbState.Port)),
		Path:   "/" + dbState.DatabaseName,
	}
	q := u.Query()
	q.Set("authSource", "admin")
	u.RawQuery = q.Encode()

	opts := options.Client().
		ApplyURI(u.String()).
		SetDirect(true).
		SetConnectTimeout(5 * time.Second).
		SetServerSelectionTimeout(5 * time.Second)

	client, err := mongo.Connect(opts)
	if err != nil {
		return nil, nil, fmt.Errorf("connecting to mongodb: %w", err)
	}
	return client, client.Database(dbState.DatabaseName), nil
}

func fetchMongoCollectionsDirect(ctx context.Context, dbState *state.Database) ([]docCollectionInfo, error) {
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()

	client, db, err := openMongoClient(ctx, dbState)
	if err != nil {
		return nil, err
	}
	defer func() { _ = client.Disconnect(context.Background()) }()

	names, err := db.ListCollectionNames(ctx, bson.D{})
	if err != nil {
		return nil, fmt.Errorf("listing collections: %w", err)
	}
	sort.Strings(names)

	cols := make([]docCollectionInfo, 0, len(names))
	for _, name := range names {
		cnt, err := db.Collection(name).EstimatedDocumentCount(ctx)
		if err != nil {
			cnt = 0
		}
		cols = append(cols, docCollectionInfo{Name: name, Count: cnt})
	}
	return cols, nil
}

func sampleMongoCollectionDirect(ctx context.Context, dbState *state.Database, collection string, limit, skip int, filterJSON string) (int64, string, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	client, db, err := openMongoClient(ctx, dbState)
	if err != nil {
		return 0, "", err
	}
	defer func() { _ = client.Disconnect(context.Background()) }()

	filterDoc, err := parseMongoFilter(filterJSON)
	if err != nil {
		return 0, "", err
	}
	if limit <= 0 {
		limit = 25
	}
	if skip < 0 {
		skip = 0
	}

	coll := db.Collection(collection)
	total, err := coll.CountDocuments(ctx, filterDoc)
	if err != nil {
		return 0, "", fmt.Errorf("counting documents: %w", err)
	}

	findOpts := options.Find().SetSkip(int64(skip)).SetLimit(int64(limit))
	cur, err := coll.Find(ctx, filterDoc, findOpts)
	if err != nil {
		return 0, "", fmt.Errorf("querying collection: %w", err)
	}
	defer cur.Close(ctx)

	var docs []bson.M
	if err := cur.All(ctx, &docs); err != nil {
		return 0, "", fmt.Errorf("reading documents: %w", err)
	}
	if docs == nil {
		docs = []bson.M{}
	}

	pretty, err := json.MarshalIndent(docs, "", "  ")
	if err != nil {
		return total, "", fmt.Errorf("formatting documents: %w", err)
	}
	return total, string(pretty), nil
}

func parseMongoFilter(raw string) (bson.D, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || trimmed == "{}" {
		return bson.D{}, nil
	}
	var doc bson.D
	if err := bson.UnmarshalExtJSON([]byte(trimmed), true, &doc); err != nil {
		return nil, fmt.Errorf("invalid JSON filter: %w", err)
	}
	return doc, nil
}

var (
	reMongoGetColl = regexp.MustCompile(`^db\.getCollection\(\s*["']([^"']+)["']\s*\)\.(.+)$`)
	reMongoDotColl = regexp.MustCompile(`^db\.([A-Za-z0-9_$-]+)\.(.+)$`)
	reMongoLimit   = regexp.MustCompile(`\.limit\(\s*(\d+)\s*\)`)
	reMongoSkip    = regexp.MustCompile(`\.skip\(\s*(\d+)\s*\)`)
)

type parsedMongoAction struct {
	kind       string // "listCollections", "runCommand", "find", "count", "insertOne", "deleteOne", "deleteMany"
	collection string
	argJSON    string
	limit      int
	skip       int
}

func parseMongoQuickExpr(expr string) (*parsedMongoAction, error) {
	s := strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(expr), ";"))
	if s == "" {
		return nil, fmt.Errorf("empty query")
	}
	if s == "show collections" || s == "db.getCollectionNames()" {
		return &parsedMongoAction{kind: "listCollections"}, nil
	}
	if strings.HasPrefix(s, "{") && strings.HasSuffix(s, "}") {
		return &parsedMongoAction{kind: "runCommand", argJSON: s}, nil
	}
	if strings.HasPrefix(s, "db.runCommand(") && strings.HasSuffix(s, ")") {
		inner := strings.TrimSpace(s[len("db.runCommand(") : len(s)-1])
		return &parsedMongoAction{kind: "runCommand", argJSON: inner}, nil
	}

	var coll, rest string
	if m := reMongoGetColl.FindStringSubmatch(s); m != nil {
		coll, rest = m[1], m[2]
	} else if m := reMongoDotColl.FindStringSubmatch(s); m != nil {
		coll, rest = m[1], m[2]
	} else {
		return nil, fmt.Errorf("unsupported MongoDB query syntax (try db.getCollection(\"name\").find({}).limit(20) or {\"ping\": 1})")
	}

	limit := 50
	if m := reMongoLimit.FindStringSubmatch(rest); m != nil {
		if v, err := strconv.Atoi(m[1]); err == nil && v > 0 {
			limit = v
		}
	}
	skip := 0
	if m := reMongoSkip.FindStringSubmatch(rest); m != nil {
		if v, err := strconv.Atoi(m[1]); err == nil && v >= 0 {
			skip = v
		}
	}

	switch {
	case strings.HasPrefix(rest, "find("):
		arg := extractCallArg(rest[len("find("):])
		return &parsedMongoAction{kind: "find", collection: coll, argJSON: arg, limit: limit, skip: skip}, nil
	case strings.HasPrefix(rest, "countDocuments("):
		arg := extractCallArg(rest[len("countDocuments("):])
		return &parsedMongoAction{kind: "count", collection: coll, argJSON: arg}, nil
	case strings.HasPrefix(rest, "estimatedDocumentCount("):
		return &parsedMongoAction{kind: "count", collection: coll, argJSON: "{}"}, nil
	case strings.HasPrefix(rest, "insertOne("):
		arg := extractCallArg(rest[len("insertOne("):])
		return &parsedMongoAction{kind: "insertOne", collection: coll, argJSON: arg}, nil
	case strings.HasPrefix(rest, "deleteOne("):
		arg := extractCallArg(rest[len("deleteOne("):])
		return &parsedMongoAction{kind: "deleteOne", collection: coll, argJSON: arg}, nil
	case strings.HasPrefix(rest, "deleteMany("):
		arg := extractCallArg(rest[len("deleteMany("):])
		return &parsedMongoAction{kind: "deleteMany", collection: coll, argJSON: arg}, nil
	default:
		return nil, fmt.Errorf("unsupported collection method in %q", s)
	}
}

func extractCallArg(s string) string {
	depth := 1
	inStr := byte(0)
	escaped := false
	for i := 0; i < len(s); i++ {
		c := s[i]
		if escaped {
			escaped = false
			continue
		}
		if inStr != 0 {
			if c == '\\' {
				escaped = true
			} else if c == inStr {
				inStr = 0
			}
			continue
		}
		if c == '"' || c == '\'' {
			inStr = c
			continue
		}
		if c == '(' {
			depth++
		} else if c == ')' {
			depth--
			if depth == 0 {
				return strings.TrimSpace(s[:i])
			}
		}
	}
	return strings.TrimSpace(s)
}

func evalMongoQueryDirect(ctx context.Context, dbState *state.Database, expr string) (string, error) {
	act, err := parseMongoQuickExpr(expr)
	if err != nil {
		return "", err
	}

	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	client, db, err := openMongoClient(ctx, dbState)
	if err != nil {
		return "", err
	}
	defer func() { _ = client.Disconnect(context.Background()) }()

	switch act.kind {
	case "listCollections":
		names, err := db.ListCollectionNames(ctx, bson.D{})
		if err != nil {
			return "", err
		}
		sort.Strings(names)
		out, _ := json.MarshalIndent(names, "", "  ")
		return string(out), nil

	case "runCommand":
		cmdDoc, err := parseMongoFilter(act.argJSON)
		if err != nil {
			return "", err
		}
		var res bson.M
		if err := db.RunCommand(ctx, cmdDoc).Decode(&res); err != nil {
			return "", err
		}
		out, _ := json.MarshalIndent(res, "", "  ")
		return string(out), nil

	case "find":
		filterDoc, err := parseMongoFilter(act.argJSON)
		if err != nil {
			return "", err
		}
		findOpts := options.Find().SetSkip(int64(act.skip)).SetLimit(int64(act.limit))
		cur, err := db.Collection(act.collection).Find(ctx, filterDoc, findOpts)
		if err != nil {
			return "", err
		}
		defer cur.Close(ctx)
		var docs []bson.M
		if err := cur.All(ctx, &docs); err != nil {
			return "", err
		}
		if docs == nil {
			docs = []bson.M{}
		}
		out, _ := json.MarshalIndent(docs, "", "  ")
		return string(out), nil

	case "count":
		filterDoc, err := parseMongoFilter(act.argJSON)
		if err != nil {
			return "", err
		}
		n, err := db.Collection(act.collection).CountDocuments(ctx, filterDoc)
		if err != nil {
			return "", err
		}
		return strconv.FormatInt(n, 10), nil

	case "insertOne":
		doc, err := parseMongoFilter(act.argJSON)
		if err != nil {
			return "", err
		}
		res, err := db.Collection(act.collection).InsertOne(ctx, doc)
		if err != nil {
			return "", err
		}
		out, _ := json.MarshalIndent(res, "", "  ")
		return string(out), nil

	case "deleteOne":
		filterDoc, err := parseMongoFilter(act.argJSON)
		if err != nil {
			return "", err
		}
		res, err := db.Collection(act.collection).DeleteOne(ctx, filterDoc)
		if err != nil {
			return "", err
		}
		out, _ := json.MarshalIndent(res, "", "  ")
		return string(out), nil

	case "deleteMany":
		filterDoc, err := parseMongoFilter(act.argJSON)
		if err != nil {
			return "", err
		}
		res, err := db.Collection(act.collection).DeleteMany(ctx, filterDoc)
		if err != nil {
			return "", err
		}
		out, _ := json.MarshalIndent(res, "", "  ")
		return string(out), nil
	}

	return "", fmt.Errorf("unsupported MongoDB operation")
}
