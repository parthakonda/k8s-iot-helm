package iotsdk

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"sync"
)

// Driver implements one protocol.
type Driver interface {
	// Describe names the protocol and lists its kinds.
	Describe() Description
	// Open checks a device's settings and returns its session. It should
	// not touch the network: connect on first use instead, so that an
	// offline device does not stop the agent from starting.
	Open(device Device) (Conn, error)
}

// Conn is the session with one device. The agent never runs two Execute
// calls on the same Conn at once.
type Conn interface {
	Execute(ctx context.Context, call Call) (interface{}, error)
	Close() error
}

// Subscriber is implemented by a Conn whose driver has stream kinds.
// Subscribe hands every incoming message to deliver until ctx is done, and
// returns an error if the stream breaks. It may run at the same time as
// Execute, so it must be safe next to it.
type Subscriber interface {
	Subscribe(ctx context.Context, call Call, deliver func(message map[string]interface{})) error
}

// Errors. Wrap what went wrong so the agent can answer with the right
// status. Any other error is reported as an internal error (500).

// Error is an error with a kind the agent understands.
type Error struct {
	Kind    string
	Timeout bool
	Err     error
}

func (e *Error) Error() string { return e.Err.Error() }
func (e *Error) Unwrap() error { return e.Err }

// DeviceError: the device is unreachable or answered with a failure (502).
func DeviceError(err error) error { return &Error{Kind: ErrorDevice, Err: err} }

// DeviceTimeout: the device did not answer in time (504).
func DeviceTimeout(err error) error { return &Error{Kind: ErrorDevice, Timeout: true, Err: err} }

// CallErrorf: the call cannot be carried out as asked (422).
func CallErrorf(format string, args ...interface{}) error {
	return &Error{Kind: ErrorCall, Err: fmt.Errorf(format, args...)}
}

// NotFoundf: the thing addressed does not exist (404).
func NotFoundf(format string, args ...interface{}) error {
	return &Error{Kind: ErrorNotFound, Err: fmt.Errorf(format, args...)}
}

func toWire(err error) *WireError {
	var typed *Error
	if errors.As(err, &typed) {
		return &WireError{Kind: typed.Kind, Message: err.Error(), Timeout: typed.Timeout}
	}
	return &WireError{Kind: ErrorInternal, Message: err.Error()}
}

// Serve runs the driver until the agent closes the connection. Call it from
// main. Anything the program prints to standard error ends up in the
// agent's log; standard output belongs to the SDK.
func Serve(driver Driver) {
	if err := ServeOn(driver, os.Stdin, os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "iotsdk:", err)
		os.Exit(1)
	}
}

// ServeOn is Serve on any pair of streams. It returns when in is closed.
func ServeOn(driver Driver, in io.Reader, out io.Writer) error {
	server := &server{
		driver:  driver,
		out:     json.NewEncoder(out),
		conns:   map[int64]Conn{},
		streams: map[int64]context.CancelFunc{},
		calls:   map[int64]context.CancelFunc{},
	}
	reader := bufio.NewReaderSize(in, 1<<16)
	var work sync.WaitGroup
	for {
		line, err := reader.ReadBytes('\n')
		if len(line) > 0 {
			var message Message
			if json.Unmarshal(line, &message) == nil && message.Method != "" {
				work.Add(1)
				go func() {
					defer work.Done()
					server.handle(message)
				}()
			}
		}
		if err != nil {
			break
		}
	}
	// The agent is gone: stop everything and release the devices.
	server.shutdown()
	work.Wait()
	return nil
}

type server struct {
	driver Driver

	writeLock sync.Mutex
	out       *json.Encoder

	lock     sync.Mutex
	nextConn int64
	conns    map[int64]Conn
	streams  map[int64]context.CancelFunc
	calls    map[int64]context.CancelFunc
}

func (s *server) send(message Message) {
	s.writeLock.Lock()
	defer s.writeLock.Unlock()
	s.out.Encode(message)
}

func (s *server) notify(method string, params interface{}) {
	encoded, err := json.Marshal(params)
	if err != nil {
		return
	}
	s.send(Message{Method: method, Params: encoded})
}

func (s *server) reply(id int64, result interface{}, err error) {
	if err != nil {
		s.send(Message{ID: id, Error: toWire(err)})
		return
	}
	encoded, encodeErr := json.Marshal(result)
	if encodeErr != nil {
		s.send(Message{ID: id, Error: &WireError{Kind: ErrorInternal, Message: "the result cannot be sent as JSON: " + encodeErr.Error()}})
		return
	}
	s.send(Message{ID: id, Result: encoded})
}

func (s *server) conn(id int64) (Conn, error) {
	s.lock.Lock()
	defer s.lock.Unlock()
	conn, found := s.conns[id]
	if !found {
		return nil, fmt.Errorf("no open connection %d", id)
	}
	return conn, nil
}

func (s *server) handle(message Message) {
	// A panic in a driver must not take the other devices down with it.
	defer func() {
		if recovered := recover(); recovered != nil {
			s.reply(message.ID, nil, fmt.Errorf("the driver panicked: %v", recovered))
		}
	}()
	decode := func(target interface{}) error {
		if err := json.Unmarshal(message.Params, target); err != nil {
			return fmt.Errorf("invalid parameters for %s: %v", message.Method, err)
		}
		return nil
	}
	empty := struct{}{}

	switch message.Method {
	case MethodDescribe:
		description := s.driver.Describe()
		description.ProtocolVersion = ProtocolVersion
		s.reply(message.ID, description, nil)

	case MethodOpen:
		var params OpenParams
		if err := decode(&params); err != nil {
			s.reply(message.ID, nil, err)
			return
		}
		conn, err := s.driver.Open(params.Device)
		if err != nil {
			s.reply(message.ID, nil, err)
			return
		}
		s.lock.Lock()
		s.nextConn++
		id := s.nextConn
		s.conns[id] = conn
		s.lock.Unlock()
		s.reply(message.ID, OpenResult{Conn: id}, nil)

	case MethodExecute:
		var params ExecuteParams
		if err := decode(&params); err != nil {
			s.reply(message.ID, nil, err)
			return
		}
		conn, err := s.conn(params.Conn)
		if err != nil {
			s.reply(message.ID, nil, err)
			return
		}
		ctx, cancel := context.WithCancel(context.Background())
		s.lock.Lock()
		s.calls[message.ID] = cancel
		s.lock.Unlock()
		output, err := conn.Execute(ctx, params.Call)
		s.lock.Lock()
		delete(s.calls, message.ID)
		s.lock.Unlock()
		cancel()
		s.reply(message.ID, ExecuteResult{Output: output}, err)

	case MethodSubscribe:
		var params SubscribeParams
		if err := decode(&params); err != nil {
			s.reply(message.ID, nil, err)
			return
		}
		conn, err := s.conn(params.Conn)
		if err != nil {
			s.reply(message.ID, nil, err)
			return
		}
		subscriber, canSubscribe := conn.(Subscriber)
		if !canSubscribe {
			s.reply(message.ID, nil, CallErrorf("this driver has no stream kinds"))
			return
		}
		ctx, cancel := context.WithCancel(context.Background())
		s.lock.Lock()
		s.streams[params.Stream] = cancel
		s.lock.Unlock()
		s.reply(message.ID, empty, nil)

		err = subscriber.Subscribe(ctx, params.Call, func(payload map[string]interface{}) {
			s.notify(NotifyMessage, MessageParams{Stream: params.Stream, Message: payload})
		})
		s.lock.Lock()
		delete(s.streams, params.Stream)
		s.lock.Unlock()
		cancel()
		ended := StreamEndedParams{Stream: params.Stream}
		if err != nil && !errors.Is(err, context.Canceled) {
			ended.Error = toWire(err)
		}
		s.notify(NotifyStreamEnded, ended)

	case MethodUnsubscribe:
		var params StreamParams
		if err := decode(&params); err != nil {
			s.reply(message.ID, nil, err)
			return
		}
		s.lock.Lock()
		cancel := s.streams[params.Stream]
		s.lock.Unlock()
		if cancel != nil {
			cancel()
		}
		s.reply(message.ID, empty, nil)

	case MethodClose:
		var params ConnParams
		if err := decode(&params); err != nil {
			s.reply(message.ID, nil, err)
			return
		}
		s.lock.Lock()
		conn := s.conns[params.Conn]
		delete(s.conns, params.Conn)
		s.lock.Unlock()
		var err error
		if conn != nil {
			err = conn.Close()
		}
		s.reply(message.ID, empty, err)

	default:
		s.reply(message.ID, nil, fmt.Errorf("unknown method %q", message.Method))
	}
}

func (s *server) shutdown() {
	s.lock.Lock()
	for _, cancel := range s.streams {
		cancel()
	}
	for _, cancel := range s.calls {
		cancel()
	}
	conns := s.conns
	s.conns = map[int64]Conn{}
	s.lock.Unlock()
	for _, conn := range conns {
		conn.Close()
	}
}

// Logf writes a line to the agent's log.
func Logf(format string, args ...interface{}) {
	fmt.Fprintf(os.Stderr, format+"\n", args...)
}
